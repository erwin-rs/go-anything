package migrate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const obligationsFile = "obligations.json"

// Obligation tracks one externally visible requirement discovered in the legacy
// codebase or live fallback journal. `app lift` refuses while any obligation
// remains open.
type Obligation struct {
	ID       string `json:"id"`
	Family   string `json:"family"` // routes | commands | tables | jobs | pages | env_vars | fallbacks
	Label    string `json:"label"`
	Source   string `json:"source"`
	Status   string `json:"status"` // open | verified | waived
	Evidence string `json:"evidence,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// FamilyAttestation records an explicit human attestation that a surface family
// has been reviewed for completeness beyond static detector coverage.
type FamilyAttestation struct {
	Family    string `json:"family"`
	Reason    string `json:"reason"`
	Timestamp string `json:"timestamp"`
}

// ObligationLedger is persisted at .go-anything/obligations.json.
type ObligationLedger struct {
	Version      int                 `json:"version"`
	UpdatedAt    string              `json:"updated_at"`
	Obligations  []Obligation        `json:"obligations"`
	Attestations []FamilyAttestation `json:"attestations,omitempty"`
}

// ObligationsReport is returned by SyncObligations / CheckObligations / WaiveObligation.
type ObligationsReport struct {
	Ready         bool                `json:"ready"`
	Total         int                 `json:"total"`
	VerifiedCount int                 `json:"verified_count"`
	WaivedCount   int                 `json:"waived_count"`
	OpenCount     int                 `json:"open_count"`
	Blockers      []Obligation        `json:"blockers,omitempty"`
	Obligations   []Obligation        `json:"obligations"`
	Attestations  []FamilyAttestation `json:"attestations,omitempty"`
}

// SyncObligations analyzes the repo, imports any live fallback journal hits,
// cross-references passing recorded evidence in migration-app.json, preserves
// prior human waivers/attestations, and saves .go-anything/obligations.json.
func SyncObligations(ctx context.Context, root, planPath string) (ObligationsReport, error) {
	analysis, err := Analyze(ctx, root)
	if err != nil {
		return ObligationsReport{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return ObligationsReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	existing, err := loadObligationLedger(project)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ObligationsReport{}, err
	}
	priorByID := make(map[string]Obligation, len(existing.Obligations))
	for _, ob := range existing.Obligations {
		priorByID[ob.ID] = ob
	}

	merged := make(map[string]Obligation)
	addItem := func(family string, item SurfaceItem) {
		ob := Obligation{
			ID:     item.ID,
			Family: family,
			Label:  item.Label,
			Source: item.Source,
			Status: "open",
		}
		if prev, ok := priorByID[ob.ID]; ok {
			if prev.Status == "waived" {
				ob.Status = "waived"
				ob.Reason = prev.Reason
			} else if prev.Status == "verified" && prev.Evidence != "" {
				ob.Status = "verified"
				ob.Evidence = prev.Evidence
			}
		}
		merged[ob.ID] = ob
	}
	for _, item := range analysis.Surface.Routes {
		addItem("routes", item)
	}
	for _, item := range analysis.Surface.Commands {
		addItem("commands", item)
	}
	for _, item := range analysis.Surface.Tables {
		addItem("tables", item)
	}
	for _, item := range analysis.Surface.Jobs {
		addItem("jobs", item)
	}
	for _, item := range analysis.Surface.Pages {
		addItem("pages", item)
	}
	for _, item := range analysis.Surface.EnvVars {
		addItem("env_vars", item)
	}

	// Import any live Strangler Fig fallback journal hits from .go-anything/fallback-journal.jsonl.
	ingestFallbackJournal(project.Name(), merged, priorByID)

	// Automatically mark obligations verified if a passing recorded manifest exercises them.
	markCoveredFromPlan(ctx, root, planPath, merged)

	// Preserve any manually added waived obligations.
	for id, prev := range priorByID {
		if _, exists := merged[id]; !exists && prev.Status == "waived" {
			merged[id] = prev
		}
	}

	list := make([]Obligation, 0, len(merged))
	for _, ob := range merged {
		list = append(list, ob)
	}
	slices.SortFunc(list, func(a, b Obligation) int {
		if a.Family != b.Family {
			return strings.Compare(a.Family, b.Family)
		}
		return strings.Compare(a.ID, b.ID)
	})

	ledger := ObligationLedger{
		Version:      1,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
		Obligations:  list,
		Attestations: existing.Attestations,
	}
	if err := saveObligationLedger(project, ledger); err != nil {
		return ObligationsReport{}, err
	}
	return summarizeObligations(ledger), nil
}

// CheckObligations reads .go-anything/obligations.json and reports open blockers.
func CheckObligations(ctx context.Context, root string) (ObligationsReport, error) {
	if err := ctx.Err(); err != nil {
		return ObligationsReport{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return ObligationsReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	ledger, err := loadObligationLedger(project)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObligationsReport{}, errors.New("no obligations ledger found (run `go-anything obligations --sync` first)")
		}
		return ObligationsReport{}, err
	}
	return summarizeObligations(ledger), nil
}

// WaiveObligation records an explicit human waiver for one obligation ID and
// appends a traceable ADR entry to migration/DECISIONS.md.
func WaiveObligation(ctx context.Context, root, id, reason string) (ObligationsReport, error) {
	if err := ctx.Err(); err != nil {
		return ObligationsReport{}, err
	}
	if strings.TrimSpace(id) == "" || strings.Contains(id, "*") {
		return ObligationsReport{}, errors.New("waive requires one exact obligation ID (wildcards are forbidden)")
	}
	if strings.TrimSpace(reason) == "" {
		return ObligationsReport{}, errors.New("waive requires a non-empty --reason explaining the human decision")
	}
	project, err := openProject(root)
	if err != nil {
		return ObligationsReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	ledger, err := loadObligationLedger(project)
	if err != nil {
		return ObligationsReport{}, err
	}
	found := false
	for i := range ledger.Obligations {
		if ledger.Obligations[i].ID == id {
			ledger.Obligations[i].Status = "waived"
			ledger.Obligations[i].Reason = strings.TrimSpace(reason)
			found = true
			break
		}
	}
	if !found {
		return ObligationsReport{}, fmt.Errorf("obligation %q not found in ledger", id)
	}
	ledger.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := saveObligationLedger(project, ledger); err != nil {
		return ObligationsReport{}, err
	}
	_ = appendDecisionADR(project.Name(), fmt.Sprintf("Waive obligation `%s`", id), reason)
	return summarizeObligations(ledger), nil
}

// AttestObligationFamily records an explicit human attestation for an obligation family.
func AttestObligationFamily(ctx context.Context, root, family, reason string) (ObligationsReport, error) {
	if err := ctx.Err(); err != nil {
		return ObligationsReport{}, err
	}
	if strings.TrimSpace(family) == "" || strings.TrimSpace(reason) == "" {
		return ObligationsReport{}, errors.New("attest requires both --attest <family> and --reason")
	}
	project, err := openProject(root)
	if err != nil {
		return ObligationsReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	ledger, err := loadObligationLedger(project)
	if err != nil {
		return ObligationsReport{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	updated := false
	for i := range ledger.Attestations {
		if ledger.Attestations[i].Family == family {
			ledger.Attestations[i].Reason = strings.TrimSpace(reason)
			ledger.Attestations[i].Timestamp = now
			updated = true
			break
		}
	}
	if !updated {
		ledger.Attestations = append(ledger.Attestations, FamilyAttestation{
			Family:    family,
			Reason:    strings.TrimSpace(reason),
			Timestamp: now,
		})
	}
	ledger.UpdatedAt = now
	if err := saveObligationLedger(project, ledger); err != nil {
		return ObligationsReport{}, err
	}
	_ = appendDecisionADR(project.Name(), fmt.Sprintf("Attest obligation family `%s`", family), reason)
	return summarizeObligations(ledger), nil
}

// BindObligation explicitly marks an obligation verified by a specific case reference.
func BindObligation(ctx context.Context, root, id, evidenceRef, reason string) (ObligationsReport, error) {
	if err := ctx.Err(); err != nil {
		return ObligationsReport{}, err
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(evidenceRef) == "" {
		return ObligationsReport{}, errors.New("bind requires --bind <id> and --evidence <unit:case>")
	}
	project, err := openProject(root)
	if err != nil {
		return ObligationsReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	ledger, err := loadObligationLedger(project)
	if err != nil {
		return ObligationsReport{}, err
	}
	found := false
	for i := range ledger.Obligations {
		if ledger.Obligations[i].ID == id {
			ledger.Obligations[i].Status = "verified"
			ledger.Obligations[i].Evidence = strings.TrimSpace(evidenceRef)
			if strings.TrimSpace(reason) != "" {
				ledger.Obligations[i].Reason = strings.TrimSpace(reason)
			}
			found = true
			break
		}
	}
	if !found {
		return ObligationsReport{}, fmt.Errorf("obligation %q not found in ledger", id)
	}
	ledger.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := saveObligationLedger(project, ledger); err != nil {
		return ObligationsReport{}, err
	}
	return summarizeObligations(ledger), nil
}

func summarizeObligations(ledger ObligationLedger) ObligationsReport {
	report := ObligationsReport{
		Total:        len(ledger.Obligations),
		Obligations:  ledger.Obligations,
		Attestations: ledger.Attestations,
	}
	for _, ob := range ledger.Obligations {
		switch ob.Status {
		case "verified":
			report.VerifiedCount++
		case "waived":
			report.WaivedCount++
		default:
			report.OpenCount++
			report.Blockers = append(report.Blockers, ob)
		}
	}
	report.Ready = report.OpenCount == 0
	return report
}

func loadObligationLedger(project *os.Root) (ObligationLedger, error) {
	parent, err := openEvidenceSubdir(project, evidenceDir, false)
	if err != nil {
		return ObligationLedger{}, err
	}
	defer parent.Close()
	data, err := readRegular(parent, obligationsFile, maxEvidenceBytes)
	if err != nil {
		return ObligationLedger{}, err
	}
	var ledger ObligationLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return ObligationLedger{}, err
	}
	return ledger, nil
}

func saveObligationLedger(project *os.Root, ledger ObligationLedger) error {
	parent, err := openEvidenceSubdir(project, evidenceDir, true)
	if err != nil {
		return err
	}
	defer parent.Close()
	data, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(parent, obligationsFile, append(data, '\n'))
}

func ingestFallbackJournal(rootAbs string, merged map[string]Obligation, prior map[string]Obligation) {
	journalPath := filepath.Join(rootAbs, evidenceDir, "fallback-journal.jsonl")
	f, err := os.Open(journalPath)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry struct {
			Method string `json:"method"`
			Path   string `json:"path"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.Path == "" {
			continue
		}
		id := "fallback:" + sanitizeID(entry.Method+"-"+entry.Path)
		ob := Obligation{
			ID:     id,
			Family: "fallbacks",
			Label:  entry.Method + " " + entry.Path,
			Source: evidenceDir + "/fallback-journal.jsonl",
			Status: "open",
		}
		if prev, ok := prior[id]; ok && prev.Status == "waived" {
			ob.Status = "waived"
			ob.Reason = prev.Reason
		}
		merged[id] = ob
	}
}

func markCoveredFromPlan(ctx context.Context, root, planPath string, merged map[string]Obligation) {
	status, err := InspectApp(ctx, root, planPath)
	if err != nil {
		return
	}
	allUnits := append(slices.Clone(status.Units), status.Integration)
	for _, u := range allUnits {
		if u.State != "ready" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(u.Manifest)))
		if err != nil {
			continue
		}
		manifestText := string(raw)
		for id, ob := range merged {
			if ob.Status == "waived" {
				continue
			}
			// Extract path or identifier from obligation label and check if a passing case exercises it.
			needle := ob.Label
			if _, after, ok := strings.Cut(needle, " "); ok {
				needle = after
			}
			if needle != "" && strings.Contains(manifestText, needle) {
				ob.Status = "verified"
				ob.Evidence = "unit:" + u.ID
				merged[id] = ob
			}
		}
	}
}

func appendDecisionADR(rootAbs, title, reason string) error {
	path := filepath.Join(rootAbs, "migration", "DECISIONS.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	entry := fmt.Sprintf("\n## Decision (%s): %s\nStatus: accepted\nReason: %s\n",
		time.Now().UTC().Format("2006-01-02"), title, strings.TrimSpace(reason))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(entry)
	return err
}
