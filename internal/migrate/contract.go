package migrate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

const contractFileName = "contract.lock.json"

// ContractLock pins a unit's baseline manifest, case list, normalizers, and
// recorded baseline evidence checksum so an agent cannot silently drop cases
// or weaken tolerances to turn a red gate green.
type ContractLock struct {
	Version        int      `json:"version"`
	Unit           string   `json:"unit"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	BaselineSHA256 string   `json:"baseline_sha256"`
	CaseIDs        []string `json:"case_ids"`
	Normalizers    []string `json:"normalizers,omitempty"`
	ContractSHA256 string   `json:"contract_sha256"`
}

// ContractReport is returned by InspectContract / WriteContract / CheckContract.
type ContractReport struct {
	Unit           string       `json:"unit"`
	ContractSHA256 string       `json:"contract_sha256"`
	Locked         bool         `json:"locked"`
	Valid          bool         `json:"valid"`
	Detail         string       `json:"detail,omitempty"`
	Lock           ContractLock `json:"lock"`
}

// ComputeContract calculates the canonical SHA-256 contract digest for a
// captured baseline manifest without modifying disk state.
func ComputeContract(ctx context.Context, root, manifestPath string) (ContractReport, error) {
	if err := ctx.Err(); err != nil {
		return ContractReport{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return ContractReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	manifestPath, err = localPath(manifestPath)
	if err != nil {
		return ContractReport{}, fmt.Errorf("manifest: %w", err)
	}
	m, manifestHash, err := loadManifest(project, manifestPath)
	if err != nil {
		return ContractReport{}, err
	}
	dir, err := openEvidenceDir(project, m.Unit, false)
	if err != nil {
		return ContractReport{}, fmt.Errorf("evidence for %q: %w", m.Unit, err)
	}
	defer dir.Close()

	baseline, err := readEvidence(dir, m, manifestHash, "baseline")
	if err != nil {
		return ContractReport{}, fmt.Errorf("baseline evidence: %w", err)
	}
	lock, err := buildContractLock(m, manifestHash, baseline)
	if err != nil {
		return ContractReport{}, err
	}

	report := ContractReport{
		Unit:           m.Unit,
		ContractSHA256: lock.ContractSHA256,
		Valid:          true,
		Lock:           lock,
	}
	if stored, err := readContractLock(dir, m.Unit); err == nil {
		report.Locked = true
		if stored.ContractSHA256 != lock.ContractSHA256 {
			report.Valid = false
			report.Detail = fmt.Sprintf("contract drift: locked %s, current %s (cases or baseline changed without re-locking)",
				stored.ContractSHA256[:12], lock.ContractSHA256[:12])
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ContractReport{}, fmt.Errorf("read contract lock: %w", err)
	}
	return report, nil
}

// WriteContract computes and persists .go-anything/<unit>/contract.lock.json.
func WriteContract(ctx context.Context, root, manifestPath string) (ContractReport, error) {
	report, err := ComputeContract(ctx, root, manifestPath)
	if err != nil {
		return ContractReport{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return ContractReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	dir, err := openEvidenceDir(project, report.Unit, true)
	if err != nil {
		return ContractReport{}, err
	}
	defer dir.Close()

	data, err := json.MarshalIndent(report.Lock, "", "  ")
	if err != nil {
		return ContractReport{}, err
	}
	data = append(data, '\n')
	if err := writeAtomic(dir, contractFileName, data); err != nil {
		return ContractReport{}, fmt.Errorf("write contract lock: %w", err)
	}
	report.Locked = true
	report.Valid = true
	report.Detail = ""
	return report, nil
}

// CheckContract validates that the current manifest and baseline match an
// expected SHA-256 contract digest (or the saved contract.lock.json when
// expectedSHA is empty).
func CheckContract(ctx context.Context, root, manifestPath, expectedSHA string) (ContractReport, error) {
	report, err := ComputeContract(ctx, root, manifestPath)
	if err != nil {
		return ContractReport{}, err
	}
	if expectedSHA != "" {
		if report.ContractSHA256 != expectedSHA {
			report.Valid = false
			report.Detail = fmt.Sprintf("contract digest mismatch: want %s, got %s", expectedSHA, report.ContractSHA256)
			return report, errors.New(report.Detail)
		}
		report.Valid = true
		report.Detail = ""
		return report, nil
	}
	if !report.Locked {
		report.Valid = false
		report.Detail = "no contract.lock.json found (run go-anything contract --write after baseline capture)"
		return report, errors.New(report.Detail)
	}
	if !report.Valid {
		return report, errors.New(report.Detail)
	}
	return report, nil
}

func buildContractLock(m manifest, manifestHash string, baseline evidence) (ContractLock, error) {
	ids := make([]string, len(m.Cases))
	type normalizedCaseDigest struct {
		ID       string `json:"id"`
		ExitCode int    `json:"exit_code"`
		Stdout   string `json:"stdout_sha256"`
		Stderr   string `json:"stderr_sha256"`
	}
	normDigests := make([]normalizedCaseDigest, len(m.Cases))
	for i, c := range m.Cases {
		ids[i] = c.ID
		rec := baseline.Cases[i]
		norm := m.Normalize.merge(c.Normalize)
		outBytes, err := base64.StdEncoding.Strict().DecodeString(*rec.Stdout)
		if err != nil {
			return ContractLock{}, err
		}
		errBytes, err := base64.StdEncoding.Strict().DecodeString(*rec.Stderr)
		if err != nil {
			return ContractLock{}, err
		}
		normDigests[i] = normalizedCaseDigest{
			ID:       c.ID,
			ExitCode: *rec.ExitCode,
			Stdout:   digest(applyStreamNormalizer(outBytes, norm)),
			Stderr:   digest(applyStreamNormalizer(errBytes, norm)),
		}
	}
	baselineNormPayload, err := json.Marshal(normDigests)
	if err != nil {
		return ContractLock{}, err
	}
	lock := ContractLock{
		Version:        1,
		Unit:           m.Unit,
		ManifestSHA256: manifestHash,
		BaselineSHA256: digest(baselineNormPayload),
		CaseIDs:        ids,
		Normalizers:    m.Normalize.Summary(),
	}
	payload, err := json.Marshal(lock)
	if err != nil {
		return ContractLock{}, err
	}
	lock.ContractSHA256 = digest(payload)
	return lock, nil
}

func readContractLock(dir *os.Root, unit string) (ContractLock, error) {
	var lock ContractLock
	data, err := readRegular(dir, contractFileName, maxManifestBytes)
	if err != nil {
		return lock, err
	}
	if err := decodeStrict(data, &lock); err != nil {
		return lock, err
	}
	if lock.Version != 1 || lock.Unit != unit || !validDigest(lock.ContractSHA256) {
		return lock, errors.New("invalid contract lock file")
	}
	expected, err := recomputeContractHash(lock)
	if err != nil || expected != lock.ContractSHA256 {
		return lock, errors.New("contract lock checksum mismatch")
	}
	return lock, nil
}

func recomputeContractHash(lock ContractLock) (string, error) {
	lock.ContractSHA256 = ""
	payload, err := json.Marshal(lock)
	if err != nil {
		return "", err
	}
	return digest(payload), nil
}

func verifyOptionalContractLock(dir *os.Root, m manifest, manifestHash string, baseline evidence) error {
	stored, err := readContractLock(dir, m.Unit)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("contract lock: %w", err)
	}
	current, err := buildContractLock(m, manifestHash, baseline)
	if err != nil {
		return err
	}
	if stored.ContractSHA256 != current.ContractSHA256 {
		if !slices.Equal(stored.CaseIDs, current.CaseIDs) {
			return fmt.Errorf("contract lock violated: case list changed (%v -> %v)", stored.CaseIDs, current.CaseIDs)
		}
		if !slices.Equal(stored.Normalizers, current.Normalizers) {
			return fmt.Errorf("contract lock violated: normalizers changed (%v -> %v)", stored.Normalizers, current.Normalizers)
		}
		return fmt.Errorf("contract lock violated: baseline or manifest drifted (locked %s, got %s)",
			stored.ContractSHA256[:12], current.ContractSHA256[:12])
	}
	return nil
}
