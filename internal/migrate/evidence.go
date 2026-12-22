// Package migrate inventories a source tree and captures repeatable behavior
// for a bounded comparison between an existing command and its Go replacement.
package migrate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	evidenceDir       = ".go-anything"
	legacyEvidenceDir = ".anything-go"
	evidenceVersion   = 2
	maxEvidenceBytes  = 16 << 20
)

// CaptureResult describes a successful capture without including output content.
type CaptureResult struct {
	Unit     string        `json:"unit"`
	Side     string        `json:"side"`
	Evidence string        `json:"evidence"`
	Cases    []CaptureCase `json:"cases"`
}

type CaptureCase struct {
	ID          string `json:"id"`
	ExitCode    int    `json:"exit_code"`
	StdoutBytes int    `json:"stdout_bytes"`
	StderrBytes int    `json:"stderr_bytes"`
}

// Comparison reports behavioral equivalence for the cases named by a manifest.
type Comparison struct {
	Unit        string           `json:"unit"`
	Ready       bool             `json:"ready"`
	Normalizers []string         `json:"normalizers,omitempty"`
	Cases       []CaseComparison `json:"cases"`
	Groups      []MismatchGroup  `json:"groups,omitempty"`
}

type CaseComparison struct {
	ID         string       `json:"id"`
	Mismatches []string     `json:"mismatches,omitempty"`
	Diffs      []StreamDiff `json:"diffs,omitempty"`
}

type evidence struct {
	Version        int            `json:"version"`
	Unit           string         `json:"unit"`
	Side           string         `json:"side"`
	ManifestSHA256 string         `json:"manifest_sha256"`
	Inputs         []fingerprint  `json:"inputs"`
	Cases          []recordedCase `json:"cases"`
	ChecksumSHA256 string         `json:"checksum_sha256,omitempty"`
}

type recordedCase struct {
	projectPaths
	ID       string  `json:"id"`
	ExitCode *int    `json:"exit_code"`
	Stdout   *string `json:"stdout"`
	Stderr   *string `json:"stderr"`
}

// Capture runs each case twice on one side and publishes evidence atomically if
// the outcomes and input fingerprints agree.
func Capture(ctx context.Context, root, manifestPath, side string) (CaptureResult, error) {
	if err := validateSide(side); err != nil {
		return CaptureResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return CaptureResult{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return CaptureResult{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	manifestPath, err = localPath(manifestPath)
	if err != nil {
		return CaptureResult{}, fmt.Errorf("manifest: %w", err)
	}
	m, manifestHash, err := loadManifest(project, manifestPath)
	if err != nil {
		return CaptureResult{}, err
	}
	return captureManifest(ctx, project, manifestPath, m, manifestHash, side)
}

func validateSide(side string) error {
	if side != "baseline" && side != "candidate" {
		return errors.New("side must be baseline or candidate")
	}
	return nil
}

func captureManifest(ctx context.Context, project *os.Root, manifestPath string, m manifest, manifestHash, side string) (CaptureResult, error) {
	if err := ctx.Err(); err != nil {
		return CaptureResult{}, err
	}
	if err := verifyManifest(project, manifestPath, manifestHash); err != nil {
		return CaptureResult{}, err
	}
	if dir, err := openEvidenceDir(project, m.Unit, false); err == nil {
		_ = dir.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return CaptureResult{}, fmt.Errorf("evidence for %q: %w", m.Unit, err)
	}
	commands, inputPaths, err := m.projectPaths(project, side)
	if err != nil {
		return CaptureResult{}, err
	}
	executables := make([]string, len(commands))
	for i, s := range m.Cases {
		executable, err := s.command(side).launchExecutable(project, commands[i])
		if err != nil {
			return CaptureResult{}, fmt.Errorf("case %q %s launch: %w", s.ID, side, err)
		}
		executables[i] = executable
	}
	inputs, err := takeSnapshot(ctx, project, inputPaths, maxInputTotalBytes)
	if err != nil {
		return CaptureResult{}, err
	}

	artifact := evidence{
		Version: evidenceVersion, Unit: m.Unit, Side: side, ManifestSHA256: manifestHash,
		Inputs: inputs, Cases: make([]recordedCase, 0, len(m.Cases)),
	}
	result := CaptureResult{
		Unit: m.Unit, Side: side, Evidence: evidenceDir + "/" + m.Unit + "/" + side + ".json",
		Cases: make([]CaptureCase, 0, len(m.Cases)),
	}
	streamLimit := m.streamLimit()
	for i, s := range m.Cases {
		norm := m.Normalize.merge(s.Normalize)
		first, err := observe(ctx, project, s, side, commands[i], executables[i], streamLimit)
		if err != nil {
			return CaptureResult{}, fmt.Errorf("case %q %s run 1: %w", s.ID, side, err)
		}
		second, err := observe(ctx, project, s, side, commands[i], executables[i], streamLimit)
		if err != nil {
			return CaptureResult{}, fmt.Errorf("case %q %s run 2: %w", s.ID, side, err)
		}
		if first.exitCode != second.exitCode ||
			!streamsEqualNormalized(first.stdout, second.stdout, norm) ||
			!streamsEqualNormalized(first.stderr, second.stderr, norm) {
			return CaptureResult{}, fmt.Errorf("case %q %s produced unstable outcomes", s.ID, side)
		}
		if s.ExpectedExitCode != nil && first.exitCode != *s.ExpectedExitCode {
			return CaptureResult{}, fmt.Errorf("case %q %s exited with %d, expected %d", s.ID, side, first.exitCode, *s.ExpectedExitCode)
		}
		artifact.Cases = append(artifact.Cases, recordedCase{
			projectPaths: commands[i],
			ID:           s.ID, ExitCode: new(first.exitCode),
			Stdout: new(base64.StdEncoding.EncodeToString(first.stdout)),
			Stderr: new(base64.StdEncoding.EncodeToString(first.stderr)),
		})
		result.Cases = append(result.Cases, CaptureCase{
			ID: s.ID, ExitCode: first.exitCode, StdoutBytes: len(first.stdout), StderrBytes: len(first.stderr),
		})
	}
	after, err := takeSnapshot(ctx, project, inputPaths, maxInputTotalBytes)
	if err != nil {
		return CaptureResult{}, err
	}
	if !slices.Equal(inputs, after) {
		return CaptureResult{}, errors.New("project inputs changed during capture")
	}
	if err := verifyCasePaths(project, m, artifact); err != nil {
		return CaptureResult{}, fmt.Errorf("during capture: %w", err)
	}
	if err := verifyManifest(project, manifestPath, manifestHash); err != nil {
		return CaptureResult{}, fmt.Errorf("during capture: %w", err)
	}
	if err := publishEvidence(ctx, project, artifact); err != nil {
		return CaptureResult{}, fmt.Errorf("publish %s evidence: %w", side, err)
	}
	return result, nil
}

// Compare validates both artifacts and their current inputs before comparing
// ordered outcomes with actionable diffs on mismatches.
func Compare(ctx context.Context, root, manifestPath string) (Comparison, error) {
	return CompareWithOptions(ctx, root, manifestPath, CompareOptions{IncludeDiffs: true})
}

// CompareWithOptions runs Compare with fine-grained diff, redaction, and case filtering.
func CompareWithOptions(ctx context.Context, root, manifestPath string, opts CompareOptions) (Comparison, error) {
	if err := ctx.Err(); err != nil {
		return Comparison{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return Comparison{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	manifestPath, err = localPath(manifestPath)
	if err != nil {
		return Comparison{}, fmt.Errorf("manifest: %w", err)
	}
	m, manifestHash, err := loadManifest(project, manifestPath)
	if err != nil {
		return Comparison{}, err
	}
	return compareManifestWithOptions(ctx, project, manifestPath, m, manifestHash, opts)
}

func compareManifest(ctx context.Context, project *os.Root, manifestPath string, m manifest, manifestHash string) (Comparison, error) {
	return compareManifestWithOptions(ctx, project, manifestPath, m, manifestHash, CompareOptions{IncludeDiffs: true})
}

func compareManifestWithOptions(ctx context.Context, project *os.Root, manifestPath string, m manifest, manifestHash string, opts CompareOptions) (Comparison, error) {
	dir, err := openEvidenceDir(project, m.Unit, false)
	if err != nil {
		return Comparison{}, fmt.Errorf("evidence for %q: %w", m.Unit, err)
	}
	defer dir.Close()
	baseline, err := readEvidence(dir, m, manifestHash, "baseline")
	if err != nil {
		return Comparison{}, fmt.Errorf("baseline evidence: %w", err)
	}
	candidate, err := readEvidence(dir, m, manifestHash, "candidate")
	if err != nil {
		return Comparison{}, fmt.Errorf("candidate evidence: %w", err)
	}
	if err := verifyOptionalContractLock(dir, m, manifestHash, baseline); err != nil {
		return Comparison{}, err
	}
	if err := verifyCurrentInputs(ctx, project, m, baseline, candidate); err != nil {
		return Comparison{}, err
	}

	comparison := Comparison{
		Unit:        m.Unit,
		Ready:       true,
		Normalizers: m.Normalize.Summary(),
		Cases:       make([]CaseComparison, 0, len(m.Cases)),
	}
	foundCase := opts.CaseID == ""
	for i, left := range baseline.Cases {
		right := candidate.Cases[i]
		if opts.CaseID != "" && left.ID != opts.CaseID {
			continue
		}
		foundCase = true
		norm := m.Normalize.merge(m.Cases[i].Normalize)
		leftOut, err := base64.StdEncoding.Strict().DecodeString(*left.Stdout)
		if err != nil {
			return Comparison{}, fmt.Errorf("decode baseline stdout for %q: %w", left.ID, err)
		}
		rightOut, err := base64.StdEncoding.Strict().DecodeString(*right.Stdout)
		if err != nil {
			return Comparison{}, fmt.Errorf("decode candidate stdout for %q: %w", right.ID, err)
		}
		leftErr, err := base64.StdEncoding.Strict().DecodeString(*left.Stderr)
		if err != nil {
			return Comparison{}, fmt.Errorf("decode baseline stderr for %q: %w", left.ID, err)
		}
		rightErr, err := base64.StdEncoding.Strict().DecodeString(*right.Stderr)
		if err != nil {
			return Comparison{}, fmt.Errorf("decode candidate stderr for %q: %w", right.ID, err)
		}
		result := CaseComparison{ID: left.ID}
		if !streamsEqualNormalized(leftOut, rightOut, norm) {
			result.Mismatches = append(result.Mismatches, "stdout")
			if opts.IncludeDiffs {
				result.Diffs = append(result.Diffs, buildStreamDiff("stdout", leftOut, rightOut, norm, opts.Redact))
			}
		}
		if !streamsEqualNormalized(leftErr, rightErr, norm) {
			result.Mismatches = append(result.Mismatches, "stderr")
			if opts.IncludeDiffs {
				result.Diffs = append(result.Diffs, buildStreamDiff("stderr", leftErr, rightErr, norm, opts.Redact))
			}
		}
		if *left.ExitCode != *right.ExitCode {
			result.Mismatches = append(result.Mismatches, "exit_code")
			if opts.IncludeDiffs {
				result.Diffs = append(result.Diffs, StreamDiff{
					Stream:        "exit_code",
					Kind:          "exit_code",
					RootCause:     "exit_code",
					Summary:       fmt.Sprintf("exit code %d vs %d", *left.ExitCode, *right.ExitCode),
					BaselineExit:  new(*left.ExitCode),
					CandidateExit: new(*right.ExitCode),
				})
			}
		}
		comparison.Ready = comparison.Ready && len(result.Mismatches) == 0
		comparison.Cases = append(comparison.Cases, result)
	}
	if !foundCase {
		return Comparison{}, fmt.Errorf("case %q not found in unit %q", opts.CaseID, m.Unit)
	}
	if opts.IncludeDiffs {
		comparison.Groups = groupMismatches(comparison.Cases)
	}
	for _, artifact := range []evidence{baseline, candidate} {
		if err := verifyCasePaths(project, m, artifact); err != nil {
			return Comparison{}, fmt.Errorf("%s evidence is stale: %w", artifact.Side, err)
		}
	}
	if err := verifyManifest(project, manifestPath, manifestHash); err != nil {
		return Comparison{}, fmt.Errorf("during comparison: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Comparison{}, err
	}
	return comparison, nil
}

func readEvidence(dir *os.Root, m manifest, manifestHash, side string) (evidence, error) {
	var artifact evidence
	name := side + ".json"
	info, err := dir.Lstat(name)
	if err != nil {
		return artifact, err
	}
	if !info.Mode().IsRegular() {
		return artifact, fmt.Errorf("%s is not a regular evidence file", name)
	}
	data, err := readRegular(dir, name, maxEvidenceBytes)
	if err != nil {
		return artifact, err
	}
	if err := decodeStrict(data, &artifact); err != nil {
		return artifact, err
	}
	if artifact.Version != evidenceVersion || artifact.Unit != m.Unit || artifact.Side != side {
		return artifact, errors.New("unexpected evidence version, unit, or side")
	}
	if !validDigest(artifact.ManifestSHA256) {
		return artifact, errors.New("invalid evidence manifest digest")
	}
	if artifact.ManifestSHA256 != manifestHash {
		return artifact, errors.New("evidence is stale because the manifest changed")
	}
	if len(artifact.Cases) != len(m.Cases) {
		return artifact, errors.New("evidence has an incomplete or unexpected case list")
	}
	for i, recorded := range artifact.Cases {
		scenario := m.Cases[i]
		if recorded.ID != scenario.ID {
			return artifact, fmt.Errorf("evidence case %d must be %q", i+1, scenario.ID)
		}
		if recorded.ExitCode == nil || *recorded.ExitCode < 0 ||
			!validStream(recorded.Stdout, m.streamLimit()) || !validStream(recorded.Stderr, m.streamLimit()) {
			return artifact, fmt.Errorf("case %q has an invalid or incomplete outcome", recorded.ID)
		}
		if scenario.ExpectedExitCode != nil && *recorded.ExitCode != *scenario.ExpectedExitCode {
			return artifact, fmt.Errorf("case %q has an unexpected exit code", recorded.ID)
		}
		hasLocalExecutable := recorded.Executable != ""
		if recorded.Dir == "" || hasLocalExecutable != scenario.command(side).explicitExecutable {
			return artifact, fmt.Errorf("case %q has missing or unexpected project paths", recorded.ID)
		}
	}
	if artifact.Inputs == nil || len(artifact.Inputs) > maxInputFiles {
		return artifact, errors.New("invalid evidence input list")
	}
	for _, input := range artifact.Inputs {
		if input.Path == "" || !validDigest(input.SHA256) {
			return artifact, errors.New("invalid evidence input fingerprint")
		}
	}
	checksum, err := artifact.checksum()
	if err != nil {
		return artifact, err
	}
	if artifact.ChecksumSHA256 != checksum {
		return artifact, errors.New("evidence checksum is missing or does not match")
	}
	return artifact, nil
}

func verifyCurrentInputs(ctx context.Context, project *os.Root, m manifest, baseline, candidate evidence) error {
	baselineCommands, baselinePaths, err := m.projectPaths(project, "baseline")
	if err != nil {
		return err
	}
	candidateCommands, candidatePaths, err := m.projectPaths(project, "candidate")
	if err != nil {
		return err
	}
	for i, paths := range baselineCommands {
		if err := baseline.Cases[i].projectPaths.check(paths); err != nil {
			return fmt.Errorf("baseline evidence case %q is stale: %w", baseline.Cases[i].ID, err)
		}
	}
	for i, paths := range candidateCommands {
		if err := candidate.Cases[i].projectPaths.check(paths); err != nil {
			return fmt.Errorf("candidate evidence case %q is stale: %w", candidate.Cases[i].ID, err)
		}
	}
	paths := append(slices.Clone(baselinePaths), candidatePaths...)
	slices.Sort(paths)
	current, err := takeSnapshot(ctx, project, slices.Compact(paths), 2*maxInputTotalBytes)
	if err != nil {
		return err
	}
	byPath := make(map[string]fingerprint, len(current))
	for _, input := range current {
		byPath[input.Path] = input
	}
	if !matchingInputs(baseline.Inputs, baselinePaths, byPath) {
		return errors.New("baseline evidence input fingerprints are stale or incomplete")
	}
	if !matchingInputs(candidate.Inputs, candidatePaths, byPath) {
		return errors.New("candidate evidence input fingerprints are stale or incomplete")
	}
	return nil
}

func matchingInputs(recorded []fingerprint, paths []string, current map[string]fingerprint) bool {
	if len(recorded) != len(paths) {
		return false
	}
	for i, path := range paths {
		if recorded[i] != current[filepath.ToSlash(path)] {
			return false
		}
	}
	return true
}

func verifyCasePaths(project *os.Root, m manifest, artifact evidence) error {
	for i, recorded := range artifact.Cases {
		if err := m.Cases[i].command(artifact.Side).verifyPaths(project, recorded.projectPaths); err != nil {
			return fmt.Errorf("case %q: %w", recorded.ID, err)
		}
	}
	return nil
}

func (a evidence) checksum() (string, error) {
	a.ChecksumSHA256 = ""
	payload, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	return digest(payload), nil
}

func validDigest(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validStream(value *string, limit int) bool {
	if value == nil || len(*value) > base64.StdEncoding.EncodedLen(limit) ||
		strings.ContainsAny(*value, "\r\n") {
		return false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(*value)
	return err == nil && len(data) <= limit
}

func openEvidenceDir(root *os.Root, unit string, create bool) (*os.Root, error) {
	parent, err := openEvidenceSubdir(root, evidenceDir, create)
	if err != nil {
		if !create && errors.Is(err, os.ErrNotExist) {
			legacyParent, legacyErr := openEvidenceSubdir(root, legacyEvidenceDir, false)
			if legacyErr != nil {
				return nil, err
			}
			defer legacyParent.Close()
			return openEvidenceSubdir(legacyParent, unit, false)
		}
		return nil, err
	}
	defer parent.Close()
	dir, err := openEvidenceSubdir(parent, unit, create)
	if err != nil && !create && errors.Is(err, os.ErrNotExist) {
		legacyParent, legacyErr := openEvidenceSubdir(root, legacyEvidenceDir, false)
		if legacyErr != nil {
			return nil, err
		}
		defer legacyParent.Close()
		return openEvidenceSubdir(legacyParent, unit, false)
	}
	return dir, err
}

func openEvidenceSubdir(root *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("evidence path %q must be a real directory", name)
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err == nil && os.SameFile(info, opened) {
		return dir, nil
	}
	_ = dir.Close()
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("evidence directory %q changed while being opened", name)
}

func publishEvidence(ctx context.Context, project *os.Root, artifact evidence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	checksum, err := artifact.checksum()
	if err != nil {
		return err
	}
	artifact.ChecksumSHA256 = checksum
	data, err := json.Marshal(artifact)
	if err != nil {
		return err
	}
	if len(data) >= maxEvidenceBytes {
		return fmt.Errorf("evidence exceeds %d bytes", maxEvidenceBytes)
	}
	data = append(data, '\n')
	dir, err := openEvidenceDir(project, artifact.Unit, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeAtomic(dir, artifact.Side+".json", data)
}

func writeAtomic(dir *os.Root, target string, data []byte) error {
	name := ".tmp-" + rand.Text()
	file, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer dir.Remove(name)
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return dir.Rename(name, target)
}
