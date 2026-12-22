package migrate

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/erwin-rs/go-anything/skills/go-anything"
)

// NextStep recommends the single best deterministic next action for an agent.
type NextStep struct {
	Stage          string   `json:"stage"`
	Action         string   `json:"action"`
	Command        string   `json:"command"`
	Argv           []string `json:"argv,omitempty"`
	Unit           string   `json:"unit,omitempty"`
	ReviewRequired bool     `json:"review_required"`
	Reason         string   `json:"reason"`
}

// Next inspects the project's migration workspace, obligations, and app status
// to return one concrete next step (or flag review_required when human input
// is needed).
func Next(ctx context.Context, root, planPath string) (NextStep, error) {
	if err := ctx.Err(); err != nil {
		return NextStep{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return NextStep{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	abs := project.Name()

	// 1. Check migration/config.json (init)
	if _, err := os.Stat(filepath.Join(abs, "migration", "config.json")); errors.Is(err, os.ErrNotExist) {
		return NextStep{
			Stage:          "init",
			Action:         "Analyze the legacy repository and initialize a Laravel for Go migration workspace",
			Command:        "go-anything analyze --root . && go-anything init --root . --profile laravel-fullstack",
			Argv:           []string{"go-anything", "analyze", "--root", "."},
			ReviewRequired: false,
			Reason:         "No migration/config.json found yet.",
		}, nil
	}

	// 2. Check obligations ledger
	obReport, obErr := CheckObligations(ctx, abs)
	if obErr != nil {
		return NextStep{
			Stage:          "obligations",
			Action:         "Sync discovered routes, tables, jobs, commands, pages, and env vars into the obligation ledger",
			Command:        "go-anything obligations --root . --sync",
			Argv:           []string{"go-anything", "obligations", "--root", ".", "--sync"},
			ReviewRequired: false,
			Reason:         "No .go-anything/obligations.json ledger found yet.",
		}, nil
	}

	// 3. Check migration-app.json
	planFile := cmp.Or(planPath, DefaultPlan)
	if _, err := os.Stat(filepath.Join(abs, filepath.FromSlash(planFile))); errors.Is(err, os.ErrNotExist) {
		return NextStep{
			Stage:          "plan",
			Action:         "Confirm ADRs in migration/DECISIONS.md with the user and create " + planFile,
			Command:        "go-anything explain whole-app",
			Argv:           []string{"go-anything", "explain", "whole-app"},
			ReviewRequired: true,
			Reason:         fmt.Sprintf("Found %d open obligations but no %s plan yet.", obReport.OpenCount, planFile),
		}, nil
	}

	// 4. Inspect whole-app verification state
	appStatus, err := InspectApp(ctx, abs, planFile)
	if err != nil {
		return NextStep{
			Stage:          "fix-plan",
			Action:         "Fix invalid app plan or manifest before capturing evidence",
			Command:        "go-anything app status --root . --plan " + planFile,
			Argv:           []string{"go-anything", "app", "status", "--root", ".", "--plan", planFile},
			ReviewRequired: false,
			Reason:         err.Error(),
		}, nil
	}
	if !appStatus.Ready {
		nextID := appStatus.Next
		var unitStatus AppUnitStatus
		if appStatus.Integration.ID == nextID {
			unitStatus = appStatus.Integration
		} else {
			for _, u := range appStatus.Units {
				if u.ID == nextID {
					unitStatus = u
					break
				}
			}
		}
		switch unitStatus.State {
		case "missing-manifest":
			return NextStep{
				Stage:   "author-manifest",
				Unit:    nextID,
				Action:  fmt.Sprintf("Create case manifest %s for unit %q and capture baseline", unitStatus.Manifest, nextID),
				Command: fmt.Sprintf("go-anything capture --root . --manifest %s --side baseline", unitStatus.Manifest),
				Argv:    []string{"go-anything", "capture", "--root", ".", "--manifest", unitStatus.Manifest, "--side", "baseline"},
				Reason:  "Unit manifest does not exist yet.",
			}, nil
		case "mismatch":
			return NextStep{
				Stage:   "fix-mismatch",
				Unit:    nextID,
				Action:  fmt.Sprintf("Inspect structured diffs for unit %q and fix the Laravel for Go implementation", nextID),
				Command: fmt.Sprintf("go-anything diff --root . --manifest %s", unitStatus.Manifest),
				Argv:    []string{"go-anything", "diff", "--root", ".", "--manifest", unitStatus.Manifest},
				Reason:  "Recorded candidate behavior diverges from baseline.",
			}, nil
		default:
			return NextStep{
				Stage:   "capture",
				Unit:    nextID,
				Action:  fmt.Sprintf("Capture missing or stale evidence for unit %q", nextID),
				Command: fmt.Sprintf("go-anything capture --root . --manifest %s --side candidate", unitStatus.Manifest),
				Argv:    []string{"go-anything", "capture", "--root", ".", "--manifest", unitStatus.Manifest, "--side", "candidate"},
				Reason:  cmp.Or(unitStatus.Detail, "Unit evidence is missing or stale."),
			}, nil
		}
	}

	// 5. All app units & integration match -> check obligation blockers
	if !obReport.Ready {
		first := obReport.Blockers[0]
		return NextStep{
			Stage:          "close-obligations",
			Action:         fmt.Sprintf("Cover obligation %q (%s) with a parity case or ask the user whether to waive it", first.ID, first.Label),
			Command:        "go-anything obligations --root . --check",
			Argv:           []string{"go-anything", "obligations", "--root", ".", "--check"},
			ReviewRequired: true,
			Reason:         fmt.Sprintf("%d obligation blocker(s) still open; human review required for any waiver.", obReport.OpenCount),
		}, nil
	}

	// 6. Ready to lift!
	return NextStep{
		Stage:          "lift",
		Action:         "Run whole-app lift to remove Strangler Fig scaffolding, emit permanent laraveltest tests, and write cutover.sh",
		Command:        "go-anything app lift --root . --emit-tests --write-cutover",
		Argv:           []string{"go-anything", "app", "lift", "--root", ".", "--emit-tests", "--write-cutover"},
		ReviewRequired: true,
		Reason:         "All units, integration checks, and obligations are ready.",
	}, nil
}

// RulesResult represents the persistent user-corrected port rules in migration/RULES.md.
type RulesResult struct {
	File  string   `json:"file"`
	Rules []string `json:"rules"`
}

// ListRules reads all recorded migration rules from migration/RULES.md.
func ListRules(root string) (RulesResult, error) {
	project, err := openProject(root)
	if err != nil {
		return RulesResult{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	rel := "migration/RULES.md"
	abs := filepath.Join(project.Name(), filepath.FromSlash(rel))
	data, err := os.ReadFile(abs)
	if errors.Is(err, os.ErrNotExist) {
		return RulesResult{File: rel, Rules: []string{}}, nil
	}
	if err != nil {
		return RulesResult{}, err
	}
	rules := []string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- [") || strings.HasPrefix(trimmed, "- ") {
			item := strings.TrimPrefix(trimmed, "- ")
			if item != "" {
				rules = append(rules, item)
			}
		}
	}
	return RulesResult{File: rel, Rules: rules}, nil
}

// AddRule appends a one-sentence behavioral rule to migration/RULES.md.
func AddRule(root, rule string) (RulesResult, error) {
	rule = strings.TrimSpace(rule)
	if rule == "" || strings.ContainsAny(rule, "\r\n") {
		return RulesResult{}, errors.New("rule must be a single non-empty sentence")
	}
	project, err := openProject(root)
	if err != nil {
		return RulesResult{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	path := filepath.Join(project.Name(), "migration", "RULES.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return RulesResult{}, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(path, []byte("# Migration Rules\n\n"), 0o644)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return RulesResult{}, err
	}
	_, writeErr := fmt.Fprintf(f, "- [%s] %s\n", time.Now().UTC().Format("2006-01-02"), rule)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return RulesResult{}, err
	}
	return ListRules(root)
}

// DoctorCheck describes one toolchain or environment diagnostic check.
type DoctorCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Fix     string `json:"fix,omitempty"`
}

// DoctorReport summarizes environment readiness for Go 1.27 + Laravel for Go migrations.
type DoctorReport struct {
	Ready  bool          `json:"ready"`
	OS     string        `json:"os"`
	Arch   string        `json:"arch"`
	Checks []DoctorCheck `json:"checks"`
}

// Doctor verifies Go 1.27+, Laravel CLI, Node.js, Git, database tools, headless
// browser, and bundled Laravel Go docs scripts.
func Doctor(ctx context.Context, root string) DoctorReport {
	checks := []DoctorCheck{}
	runVer := func(bin string, args ...string) string {
		c := exec.CommandContext(ctx, bin, args...)
		out, err := c.CombinedOutput()
		if err != nil {
			return ""
		}
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		return first
	}

	// 1. Go 1.27+
	goPath, err := exec.LookPath("go")
	goCheck := DoctorCheck{Name: "go (1.27+ required by Laravel for Go)", Fix: "Install Go 1.27+ from https://go.dev/dl/"}
	if err == nil {
		goCheck.Path = goPath
		goCheck.Version = runVer(goPath, "version")
		goCheck.OK = strings.Contains(goCheck.Version, "go1.27") || strings.Contains(goCheck.Version, "go1.28") || strings.Contains(goCheck.Version, "go1.29") || strings.Contains(goCheck.Version, "go2.")
	}
	checks = append(checks, goCheck)

	// 2. Laravel CLI
	lCheck := DoctorCheck{Name: "laravel CLI", Fix: "curl -fsSL https://laravel.com/install.sh | sh"}
	if lp, err := findLaravelCLI(); err == nil {
		lCheck.Path = lp
		lCheck.Version = runVer(lp, "--version")
		lCheck.OK = strings.HasPrefix(lCheck.Version, "Laravel CLI")
		if !lCheck.OK {
			lCheck.Fix = "Ensure ~/.laravel/bin appears ahead of Composer/Herd on PATH"
		}
	}
	checks = append(checks, lCheck)

	// 3. Node.js (required for Laravel Go Inertia/Vite Plus frontend)
	nCheck := DoctorCheck{Name: "node (LTS for Inertia/Vite Plus)", Fix: "Install Node.js LTS from https://nodejs.org/en/download"}
	if np, err := exec.LookPath("node"); err == nil {
		nCheck.Path = np
		nCheck.Version = runVer(np, "-v")
		nCheck.OK = nCheck.Version != ""
	}
	checks = append(checks, nCheck)

	// 4. Git
	gCheck := DoctorCheck{Name: "git", Fix: "Install Git from https://git-scm.com/downloads"}
	if gp, err := exec.LookPath("git"); err == nil {
		gCheck.Path = gp
		gCheck.Version = runVer(gp, "--version")
		gCheck.OK = gCheck.Version != ""
	}
	checks = append(checks, gCheck)

	// 5. Optional: Database CLIs (psql / sqlite3)
	dbCheck := DoctorCheck{Name: "database tools (psql / sqlite3)", Fix: "Install PostgreSQL (default) or sqlite3 for probe-db"}
	if p, err := exec.LookPath("psql"); err == nil {
		dbCheck.OK, dbCheck.Path, dbCheck.Version = true, p, runVer(p, "--version")
	} else if s, err := exec.LookPath("sqlite3"); err == nil {
		dbCheck.OK, dbCheck.Path, dbCheck.Version = true, s, runVer(s, "--version")
	}
	checks = append(checks, dbCheck)

	// 6. Optional: Headless browser (for probe-browser)
	bCheck := DoctorCheck{Name: "headless browser (chrome/chromium for probe-browser)", Fix: "Install Google Chrome or Chromium for frontend DOM/SEO parity"}
	if bp, err := findHeadlessBrowser(); err == nil {
		bCheck.OK, bCheck.Path, bCheck.Version = true, bp, runVer(bp, "--version")
	}
	checks = append(checks, bCheck)

	// 7. Project Laravel Go version-matched docs helper (if inside or pointing at a Laravel Go app)
	if abs, err := filepath.Abs(cmp.Or(root, ".")); err == nil {
		script := filepath.Join(abs, ".agents", "skills", "writing-laravel-go-apps", "scripts", "docs-path.sh")
		if _, err := os.Stat(script); err == nil {
			checks = append(checks, DoctorCheck{
				Name:    "laravel-go offline docs-path.sh",
				OK:      true,
				Path:    script,
				Version: runVer("sh", script),
			})
		}
	}

	ready := goCheck.OK && lCheck.OK && gCheck.OK
	return DoctorReport{
		Ready:  ready,
		OS:     runtime.GOOS,
		Arch:   runtime.GOARCH,
		Checks: checks,
	}
}

// SetupResult summarizes agent skill installation and MCP configuration snippets.
type SetupResult struct {
	InstalledPaths []string          `json:"installed_paths"`
	MCPConfigs     map[string]string `json:"mcp_configs"`
}

// Setup installs the go-anything SKILL.md and progressive topics into the project
// (.agents/skills/go-anything) or user global (~/.agents/skills/go-anything)
// directory and returns ready-to-paste MCP client commands.
func Setup(root string, global, dryRun bool) (SetupResult, error) {
	var targetDir string
	if global {
		home, err := os.UserHomeDir()
		if err != nil {
			return SetupResult{}, err
		}
		targetDir = filepath.Join(home, ".agents", "skills", "go-anything")
	} else {
		project, err := openProject(cmp.Or(root, "."))
		if err != nil {
			return SetupResult{}, fmt.Errorf("project root: %w", err)
		}
		defer project.Close()
		targetDir = filepath.Join(project.Name(), ".agents", "skills", "go-anything")
	}

	absRoot, _ := filepath.Abs(cmp.Or(root, "."))
	res := SetupResult{
		InstalledPaths: []string{},
		MCPConfigs: map[string]string{
			"codex":       fmt.Sprintf("codex mcp add go-anything -- go-anything mcp --root %s --allow-exec", absRoot),
			"claude_code": fmt.Sprintf("claude mcp add go-anything -- go-anything mcp --root %s --allow-exec", absRoot),
			"stdio_json":  fmt.Sprintf(`{"command":"go-anything","args":["mcp","--root",%q,"--allow-exec"]}`, absRoot),
		},
	}

	files := map[string]string{
		"SKILL.md": skill.Markdown,
	}
	for _, topic := range skill.Topics() {
		body, err := skill.Topic(topic)
		if err == nil {
			files[filepath.FromSlash("topics/"+topic+".md")] = body
		}
	}

	for rel, content := range files {
		dest := filepath.Join(targetDir, rel)
		res.InstalledPaths = append(res.InstalledPaths, dest)
		if dryRun {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return SetupResult{}, err
		}
		if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
			return SetupResult{}, err
		}
	}
	return res, nil
}

// TrapCase describes one cross-language edge-case payload generated by `fuzz --traps`.
type TrapCase struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Payload  string `json:"payload"`
	Why      string `json:"why"`
}

// TrapSuite returns deterministic cross-language semantic traps that commonly
// break naive rewrites to Go / Laravel for Go.
func TrapSuite() []TrapCase {
	return []TrapCase{
		{ID: "utf8-emoji-cjk", Category: "unicode", Payload: "¡Hola, 世界! 🚀 café naïve — 日本語", Why: "Catches UTF-16 code-unit length vs UTF-8 byte/rune length mismatches."},
		{ID: "empty-string", Category: "boundary", Payload: "", Why: "Catches empty vs missing/nil input handling."},
		{ID: "whitespace-only", Category: "whitespace", Payload: "   \t\r\n  ", Why: "Catches Laravel TrimStrings middleware or CRLF normalization differences."},
		{ID: "html-json-chars", Category: "json", Payload: `{"html":"<script>a & b > c</script>","empty":[]}`, Why: "Catches Go encoding/json HTML escaping (<>&) and nil slice vs [] serialization."},
		{ID: "numeric-bounds", Category: "numbers", Payload: `{"zero":-0,"big_int":9007199254740993,"float":0.1,"neg_mod":-7}`, Why: "Catches JS IEEE-754 precision limits, -0, and Python vs Go negative modulo."},
		{ID: "null-vs-missing", Category: "json", Payload: `{"present_null":null,"zero":0,"empty":""}`, Why: "Catches Go zero-value defaults masking null or absent fields."},
		{ID: "sql-special-chars", Category: "database", Payload: `O'Reilly "quoted" %_\\; DROP TABLE users;--`, Why: "Verifies parameterized SQL bindings and quote preservation."},
		{ID: "unicode-regex-traps", Category: "regex", Payload: "İstanbʊl Kelvin ١٢٣\u200d👨‍👩‍👧‍👦", Why: "Catches RE2 ASCII \\w/\\d vs Unicode case-folding and ZWJ sequences."},
		{ID: "trailing-slash-path", Category: "http", Payload: "/api/items/", Why: "Laravel for Go's kernel trims trailing slashes; verify whether legacy treated it differently."},
		{ID: "deep-json-keys", Category: "json", Payload: `{"z":1,"a":2,"m":{"b":true,"a":false}}`, Why: "Surfaces JSON object key-ordering assumptions."},
	}
}

// TrapHTTPSequence builds a ready-to-pipe probe-http JSON sequence exercising
// common HTTP traps against a given API path.
func TrapHTTPSequence(path string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	spec := httpProbe{
		Requests: []probeRequest{
			{Name: "get-base", Method: "GET", Path: trimmed, ResponseHeaders: []string{"Content-Type"}},
			{Name: "get-trailing-slash", Method: "GET", Path: trimmed + "/", ResponseHeaders: []string{"Content-Type", "Location"}},
			{Name: "post-utf8", Method: "POST", Path: trimmed, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"text":"¡Hola, 世界! <tag>&\"' 🚀","items":[]}`, ResponseHeaders: []string{"Content-Type"}},
			{Name: "post-empty", Method: "POST", Path: trimmed, Headers: map[string]string{"Content-Type": "application/json"}, Body: "", ResponseHeaders: []string{"Content-Type"}},
			{Name: "method-not-allowed", Method: "DELETE", Path: trimmed, ResponseHeaders: []string{"Content-Type", "Allow"}},
			{Name: "not-found", Method: "GET", Path: "/__go_anything_missing_route_check__", ResponseHeaders: []string{"Content-Type"}},
		},
	}
	b, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
