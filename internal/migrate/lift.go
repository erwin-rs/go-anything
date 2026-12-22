package migrate

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// LiftOptions controls `go-anything app lift`, which verifies migration
// completeness, runs Go/Laravel Go quality gates, emits permanent laraveltest
// feature tests, checks for lingering Strangler Fig wiring, and generates an
// interactive cutover.sh script.
type LiftOptions struct {
	Root           string
	Plan           string
	TargetDir      string // optional override; auto-read from migration/config.json if present
	EmitTests      bool
	WriteCutover   bool
	AllowFallbacks bool
	SkipGoChecks   bool
}

// LiftReport summarizes every lift precondition check and generated artifact.
type LiftReport struct {
	Ready            bool     `json:"ready"`
	App              string   `json:"app"`
	TargetDir        string   `json:"target_dir,omitempty"`
	UsesLaravelGo    bool     `json:"uses_laravel_go"`
	Blockers         []string `json:"blockers,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	EmittedTestFile  string   `json:"emitted_test_file,omitempty"`
	EmittedTestCount int      `json:"emitted_test_count,omitzero"`
	CutoverScript    string   `json:"cutover_script,omitempty"`
	ChecksPassed     []string `json:"checks_passed,omitempty"`
}

// LiftApp verifies that every unit, integration case, obligation, and Go build
// check passes, then promotes the migrated application into a permanent
// standalone Laravel for Go (or pure Go) codebase.
func LiftApp(ctx context.Context, opts LiftOptions) (LiftReport, error) {
	if err := ctx.Err(); err != nil {
		return LiftReport{}, err
	}
	project, err := openProject(cmp.Or(opts.Root, "."))
	if err != nil {
		return LiftReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	rootAbs := project.Name()

	report := LiftReport{Ready: true}

	// Load optional migration/config.json metadata.
	targetRel := opts.TargetDir
	if raw, err := os.ReadFile(filepath.Join(rootAbs, "migration", "config.json")); err == nil {
		var meta struct {
			TargetDir     string `json:"target_dir"`
			UsesLaravelGo bool   `json:"uses_laravel_go"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			if targetRel == "" {
				targetRel = meta.TargetDir
			}
			report.UsesLaravelGo = meta.UsesLaravelGo
		}
	}
	report.TargetDir = targetRel

	// 1. Require whole-app parity gate == ready.
	appStatus, err := InspectApp(ctx, rootAbs, opts.Plan)
	if err != nil {
		return LiftReport{}, fmt.Errorf("app gate: %w", err)
	}
	report.App = appStatus.App
	if !appStatus.Ready {
		report.Ready = false
		report.Blockers = append(report.Blockers, fmt.Sprintf("app gate is not ready (next unfinished unit: %q)", appStatus.Next))
	} else {
		report.ChecksPassed = append(report.ChecksPassed, "app_gate")
	}

	// 2. Require 0 open obligations if obligations.json exists.
	if ob, err := CheckObligations(ctx, rootAbs); err == nil {
		if !ob.Ready {
			report.Ready = false
			for _, bl := range ob.Blockers {
				report.Blockers = append(report.Blockers, fmt.Sprintf("open obligation %s (%s: %s)", bl.ID, bl.Family, bl.Label))
			}
		} else {
			report.ChecksPassed = append(report.ChecksPassed, fmt.Sprintf("obligations (%d verified, %d waived)", ob.VerifiedCount, ob.WaivedCount))
		}
	}

	// 3. Check Strangler Fig fallback journal for unaddressed fallbacks.
	if !opts.AllowFallbacks {
		journalPath := filepath.Join(rootAbs, evidenceDir, "fallback-journal.jsonl")
		if hits := readUniqueFallbackPaths(journalPath); len(hits) > 0 {
			report.Ready = false
			report.Blockers = append(report.Blockers, fmt.Sprintf("fallback journal still records %d legacy route(s): %s", len(hits), strings.Join(hits, ", ")))
		}
	}

	// 4. Inspect target Go/Laravel Go project and run gofmt + go vet + go test -race.
	if targetRel != "" {
		cleanTarget, err := localPath(targetRel)
		if err != nil {
			return LiftReport{}, fmt.Errorf("target_dir: %w", err)
		}
		targetAbs := filepath.Join(rootAbs, cleanTarget)
		if goMod, err := os.ReadFile(filepath.Join(targetAbs, "go.mod")); err == nil {
			if strings.Contains(string(goMod), "go.laravel.com") {
				report.UsesLaravelGo = true
			}
			if strings.Contains(string(goMod), "github.com/erwin-rs/go-anything/laravel") {
				report.Warnings = append(report.Warnings, "target go.mod still references github.com/erwin-rs/go-anything/laravel; remove it from bootstrap/app.go and run `go mod tidy` to ship pure Laravel for Go")
			}
			if boot, err := os.ReadFile(filepath.Join(targetAbs, "bootstrap", "app.go")); err == nil {
				if strings.Contains(string(boot), "go-anything/laravel") {
					report.Warnings = append(report.Warnings, "bootstrap/app.go still registers go-anything/laravel Strangler Fig middleware")
				}
			}
			if !opts.SkipGoChecks {
				if err := runTargetGoChecks(ctx, targetAbs); err != nil {
					report.Ready = false
					report.Blockers = append(report.Blockers, err.Error())
				} else {
					report.ChecksPassed = append(report.ChecksPassed, "gofmt", "go_vet", "go_test_race")
				}
			}
		}
	}

	if !report.Ready {
		return report, nil
	}

	// 5. Emit permanent regression test file from verified probe-http manifests.
	if opts.EmitTests {
		testFile, count, err := emitParityTests(rootAbs, appStatus, report.TargetDir, report.UsesLaravelGo)
		if err != nil {
			return LiftReport{}, fmt.Errorf("emit parity tests: %w", err)
		}
		if count > 0 {
			report.EmittedTestFile = testFile
			report.EmittedTestCount = count
		}
	}

	// 6. Write interactive cutover.sh checklist.
	if opts.WriteCutover {
		scriptRel, err := writeCutoverScript(rootAbs, report)
		if err != nil {
			return LiftReport{}, fmt.Errorf("write cutover script: %w", err)
		}
		report.CutoverScript = scriptRel
	}

	return report, nil
}

func readUniqueFallbackPaths(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Path != "" {
			seen[entry.Method+" "+entry.Path] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func runTargetGoChecks(ctx context.Context, targetAbs string) error {
	fmtCmd := exec.CommandContext(ctx, "gofmt", "-l", ".")
	fmtCmd.Dir = targetAbs
	if out, err := fmtCmd.Output(); err != nil {
		return fmt.Errorf("gofmt failed: %w", err)
	} else if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		return fmt.Errorf("unformatted Go files in target: %s", strings.ReplaceAll(trimmed, "\n", ", "))
	}

	vetCmd := exec.CommandContext(ctx, "go", "vet", "./...")
	vetCmd.Dir = targetAbs
	if out, err := vetCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go vet failed: %w\n%s", err, truncateStr(string(out), 300))
	}

	testCmd := exec.CommandContext(ctx, "go", "test", "-race", "./...")
	testCmd.Dir = targetAbs
	if out, err := testCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go test -race failed: %w\n%s", err, truncateStr(string(out), 300))
	}
	return nil
}

type emittedCase struct {
	UnitID   string
	CaseID   string
	Requests []probeRequest
	Statuses []int
}

func emitParityTests(rootAbs string, status AppStatus, targetDir string, usesLaravelGo bool) (string, int, error) {
	allUnits := append(slices.Clone(status.Units), status.Integration)
	var cases []emittedCase
	for _, u := range allUnits {
		rawManifest, err := os.ReadFile(filepath.Join(rootAbs, filepath.FromSlash(u.Manifest)))
		if err != nil {
			continue
		}
		var m manifest
		if json.Unmarshal(rawManifest, &m) != nil {
			continue
		}
		// Load baseline evidence to extract recorded HTTP statuses.
		evPath := filepath.Join(rootAbs, evidenceDir, u.ID, "baseline.json")
		rawEv, err := os.ReadFile(evPath)
		if err != nil {
			continue
		}
		var ev evidence
		if json.Unmarshal(rawEv, &ev) != nil {
			continue
		}
		for i, sc := range m.Cases {
			var hp httpProbe
			if json.Unmarshal([]byte(sc.Stdin), &hp) != nil || len(hp.Requests) == 0 {
				continue
			}
			var statuses []int
			if i < len(ev.Cases) && ev.Cases[i].Stdout != nil {
				if decoded, err := decodeBase64String(*ev.Cases[i].Stdout); err == nil {
					var resps []probeResponse
					if json.Unmarshal(decoded, &resps) == nil {
						for _, r := range resps {
							statuses = append(statuses, r.Status)
						}
					}
				}
			}
			cases = append(cases, emittedCase{
				UnitID:   u.ID,
				CaseID:   sc.ID,
				Requests: hp.Requests,
				Statuses: statuses,
			})
		}
	}
	if len(cases) == 0 {
		return "", 0, nil
	}

	var destRel string
	var src strings.Builder
	if usesLaravelGo && targetDir != "" {
		destRel = filepath.ToSlash(filepath.Join(targetDir, "tests", "feature", "parity_generated_test.go"))
		src.WriteString(`// Code generated by go-anything app lift. Permanent Laravel for Go regression tests.
package feature_test

import (
	"testing"

	"app/tests"
)

func TestMigratedParityContracts(t *testing.T) {
	client := tests.New(t)
`)
		for _, ec := range cases {
			fmt.Fprintf(&src, "\n\tt.Run(%q, func(t *testing.T) {\n", ec.UnitID+"/"+ec.CaseID)
			for idx, req := range ec.Requests {
				method := cmp.Or(req.Method, http.MethodGet)
				wantStatus := http.StatusOK
				if idx < len(ec.Statuses) && ec.Statuses[idx] > 0 {
					wantStatus = ec.Statuses[idx]
				}
				if strings.Contains(req.Path, "{{") {
					fmt.Fprintf(&src, "\t\t_ = %q // bound %s %s -> expected status %d (chain from prior step response)\n", req.Path, method, req.Path, wantStatus)
					continue
				}
				switch method {
				case http.MethodGet:
					fmt.Fprintf(&src, "\t\tclient.Get(%q).AssertStatus(%d)\n", req.Path, wantStatus)
				case http.MethodDelete:
					fmt.Fprintf(&src, "\t\tclient.Delete(%q).AssertStatus(%d)\n", req.Path, wantStatus)
				default:
					fmt.Fprintf(&src, "\t\t_ = %q // %s %s -> expected status %d (verify with PostJSON/PutJSON + payload)\n", req.Path, method, req.Path, wantStatus)
				}
			}
			src.WriteString("\t})\n")
		}
		src.WriteString("}\n")
	} else {
		destRel = "migration/parity_contracts_summary.json"
		b, err := json.MarshalIndent(cases, "", "  ")
		if err != nil {
			return "", 0, err
		}
		src.Write(b)
		src.WriteByte('\n')
	}

	destAbs := filepath.Join(rootAbs, filepath.FromSlash(destRel))
	if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(destAbs, []byte(src.String()), 0o644); err != nil {
		return "", 0, err
	}
	return destRel, len(cases), nil
}

func decodeBase64String(s string) ([]byte, error) {
	var raw []byte
	if err := json.Unmarshal([]byte(`"`+s+`"`), &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func writeCutoverScript(rootAbs string, report LiftReport) (string, error) {
	rel := "migration/cutover.sh"
	abs := filepath.Join(rootAbs, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	target := cmp.Or(report.TargetDir, ".")
	script := fmt.Sprintf(`#!/usr/bin/env bash
# Interactive production cutover checklist generated by go-anything app lift.
# App: %s | Laravel for Go: %v | Target: %s
set -euo pipefail

step() {
  printf '\n==> %%s\n' "$1"
  read -r -p "Press Enter when ready (Ctrl+C to abort)... " _
}

step "1. Confirm final verification gate & zero obligation blockers"
go-anything app gate
if [ -f .go-anything/obligations.json ]; then
  go-anything obligations --check
fi

step "2. Build production frontend (if present) and single Go binary in %s"
(
  cd %q
  if [ -f package.json ]; then
    npm ci && npm run build
  fi
  CGO_ENABLED=0 go build -o app .
  go test -race ./...
)

step "3. Verify production env vars (APP_ENV=production, APP_DEBUG=false, APP_KEY, DATABASE_URL)"
echo "Check that APP_DEBUG=false and production DATABASE_URL/APP_KEY are set."
echo "If deploying to Laravel Cloud: Build='npm ci && npm run build && go build -o app .', Deploy='./app migrate --force'."

step "4. Run database migrations before shifting traffic"
echo "Run on target host: ./app migrate --force"

step "5. Smoke-check health route /up before retiring legacy"
echo "Verify: curl -fsS http://127.0.0.1:8000/up"

step "6. Rollback plan"
echo "Keep the legacy deployment warm until traffic stabilizes; re-point load balancer or set GO_ANYTHING_UNIT_<ID>=legacy if rolling back."

printf '\nCutover checklist completed.\n'
`, report.App, report.UsesLaravelGo, target, target, target)

	if err := os.WriteFile(abs, []byte(script), 0o755); err != nil {
		return "", err
	}
	return rel, nil
}
