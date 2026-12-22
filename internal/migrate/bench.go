package migrate

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// SideBench summarizes timed latency percentiles for one implementation side.
type SideBench struct {
	Iterations int     `json:"iterations"`
	MinMS      float64 `json:"min_ms"`
	P50MS      float64 `json:"p50_ms"`
	P95MS      float64 `json:"p95_ms"`
	MeanMS     float64 `json:"mean_ms"`
	BinaryKB   int64   `json:"binary_kb,omitzero"`
}

// CaseBench compares baseline vs candidate timings for one scenario.
type CaseBench struct {
	ID        string    `json:"id"`
	Baseline  SideBench `json:"baseline"`
	Candidate SideBench `json:"candidate"`
	Speedup   float64   `json:"speedup"`
	Verdict   string    `json:"verdict"` // faster | comparable | slower
}

// BenchReport holds benchmark results for a manifest unit and is persisted to
// .go-anything/<unit>/bench.json for PR reports.
type BenchReport struct {
	Unit       string      `json:"unit"`
	Timestamp  string      `json:"timestamp"`
	Iterations int         `json:"iterations"`
	Cases      []CaseBench `json:"cases"`
	Verdict    string      `json:"verdict"`
}

// Benchmark times baseline vs candidate across every case in a manifest
// (1 warmup run + N timed runs) and saves .go-anything/<unit>/bench.json.
func Benchmark(ctx context.Context, root, manifestPath string, iterations int) (BenchReport, error) {
	if iterations < 1 {
		iterations = 5
	}
	if iterations > 100 {
		return BenchReport{}, fmt.Errorf("iterations must be between 1 and 100")
	}
	project, err := openProject(root)
	if err != nil {
		return BenchReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()
	manifestPath, err = localPath(manifestPath)
	if err != nil {
		return BenchReport{}, fmt.Errorf("manifest: %w", err)
	}
	m, _, err := loadManifest(project, manifestPath)
	if err != nil {
		return BenchReport{}, err
	}

	baseCmds, _, err := m.projectPaths(project, "baseline")
	if err != nil {
		return BenchReport{}, err
	}
	candCmds, _, err := m.projectPaths(project, "candidate")
	if err != nil {
		return BenchReport{}, err
	}

	report := BenchReport{
		Unit:       m.Unit,
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		Iterations: iterations,
		Cases:      make([]CaseBench, 0, len(m.Cases)),
	}

	slowerCount := 0
	fasterCount := 0
	streamLimit := m.streamLimit()
	for i, s := range m.Cases {
		baseExe, err := s.Baseline.launchExecutable(project, baseCmds[i])
		if err != nil {
			return BenchReport{}, fmt.Errorf("case %q baseline: %w", s.ID, err)
		}
		candExe, err := s.Candidate.launchExecutable(project, candCmds[i])
		if err != nil {
			return BenchReport{}, fmt.Errorf("case %q candidate: %w", s.ID, err)
		}

		baseStats, err := timeSide(ctx, project, s, "baseline", baseCmds[i], baseExe, streamLimit, iterations)
		if err != nil {
			return BenchReport{}, fmt.Errorf("case %q baseline: %w", s.ID, err)
		}
		candStats, err := timeSide(ctx, project, s, "candidate", candCmds[i], candExe, streamLimit, iterations)
		if err != nil {
			return BenchReport{}, fmt.Errorf("case %q candidate: %w", s.ID, err)
		}
		if candCmds[i].Executable != "" {
			if info, err := os.Stat(filepath.Join(project.Name(), filepath.FromSlash(candCmds[i].Executable))); err == nil {
				candStats.BinaryKB = info.Size() / 1024
			}
		}

		speedup := 1.0
		if candStats.P50MS > 0 {
			speedup = baseStats.P50MS / candStats.P50MS
		}
		verdict := "comparable"
		switch {
		case speedup >= 1.15:
			verdict = "faster"
			fasterCount++
		case speedup <= 0.85:
			verdict = "slower"
			slowerCount++
		}
		report.Cases = append(report.Cases, CaseBench{
			ID:        s.ID,
			Baseline:  baseStats,
			Candidate: candStats,
			Speedup:   round2(speedup),
			Verdict:   verdict,
		})
	}

	switch {
	case slowerCount > 0 && fasterCount == 0:
		report.Verdict = "slower"
	case fasterCount > 0 && slowerCount == 0:
		report.Verdict = "faster"
	default:
		report.Verdict = "mixed"
	}

	if dir, err := openEvidenceDir(project, m.Unit, true); err == nil {
		defer dir.Close()
		if raw, err := json.MarshalIndent(report, "", "  "); err == nil {
			_ = writeAtomic(dir, "bench.json", append(raw, '\n'))
		}
	}
	return report, nil
}

func timeSide(ctx context.Context, project *os.Root, s scenario, side string, paths projectPaths, exe string, streamLimit, iterations int) (SideBench, error) {
	// Warmup run (untimed)
	if _, err := observe(ctx, project, s, side, paths, exe, streamLimit); err != nil {
		return SideBench{}, err
	}
	samples := make([]float64, 0, iterations)
	var sum float64
	for range iterations {
		start := time.Now()
		if _, err := observe(ctx, project, s, side, paths, exe, streamLimit); err != nil {
			return SideBench{}, err
		}
		ms := float64(time.Since(start).Microseconds()) / 1000.0
		samples = append(samples, ms)
		sum += ms
	}
	slices.Sort(samples)
	p50 := samples[len(samples)/2]
	p95Idx := min(len(samples)-1, int(float64(len(samples))*0.95))
	return SideBench{
		Iterations: iterations,
		MinMS:      round2(samples[0]),
		P50MS:      round2(p50),
		P95MS:      round2(samples[p95Idx]),
		MeanMS:     round2(sum / float64(len(samples))),
	}, nil
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

// GenerateReport builds a PR-ready Markdown summary combining whole-app gate
// evidence, obligations ledger status, and saved benchmark numbers.
func GenerateReport(ctx context.Context, root, planPath string) (string, error) {
	abs, err := filepath.Abs(cmp.Or(root, "."))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Go Anything Migration Report\n\n")
	fmt.Fprintf(&b, "- **Generated**: %s\n", time.Now().UTC().Format(time.RFC3339))

	if cfgRaw, err := os.ReadFile(filepath.Join(abs, "migration", "config.json")); err == nil {
		var meta map[string]any
		if json.Unmarshal(cfgRaw, &meta) == nil {
			fmt.Fprintf(&b, "- **Target Profile**: `%v` (Laravel for Go: `%v`, Database: `%v`)\n",
				meta["profile"], meta["uses_laravel_go"], meta["database"])
		}
	}

	if appStatus, err := InspectApp(ctx, abs, planPath); err == nil {
		fmt.Fprintf(&b, "- **App**: `%s` · **Ready**: `%v`\n\n", appStatus.App, appStatus.Ready)
		b.WriteString("## Unit & Integration Parity Gate\n\n")
		b.WriteString("| Unit | Manifest | State | Cases |\n| --- | --- | --- | --- |\n")
		all := append(slices.Clone(appStatus.Units), appStatus.Integration)
		for _, u := range all {
			caseCount := "-"
			if u.Comparison != nil {
				matched := 0
				for _, c := range u.Comparison.Cases {
					if len(c.Mismatches) == 0 {
						matched++
					}
				}
				caseCount = fmt.Sprintf("%d/%d", matched, len(u.Comparison.Cases))
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s |\n", u.ID, u.Manifest, u.State, caseCount)
		}
		b.WriteByte('\n')

		// Include any saved bench.json artifacts.
		hasBench := false
		for _, u := range all {
			benchRaw, err := os.ReadFile(filepath.Join(abs, evidenceDir, u.ID, "bench.json"))
			if err != nil {
				continue
			}
			var br BenchReport
			if json.Unmarshal(benchRaw, &br) != nil {
				continue
			}
			if !hasBench {
				b.WriteString("## Performance Benchmarks\n\n")
				b.WriteString("| Unit | Case | Baseline p50 (ms) | Candidate p50 (ms) | Speedup | Verdict |\n| --- | --- | ---: | ---: | ---: | --- |\n")
				hasBench = true
			}
			for _, c := range br.Cases {
				fmt.Fprintf(&b, "| `%s` | `%s` | %.2f | %.2f | %.2fx | `%s` |\n",
					br.Unit, c.ID, c.Baseline.P50MS, c.Candidate.P50MS, c.Speedup, c.Verdict)
			}
		}
		if hasBench {
			b.WriteByte('\n')
		}
	}

	if ob, err := CheckObligations(ctx, abs); err == nil {
		b.WriteString("## Obligation Ledger\n\n")
		fmt.Fprintf(&b, "- **Total**: %d · **Verified**: %d · **Waived**: %d · **Open Blockers**: %d\n\n",
			ob.Total, ob.VerifiedCount, ob.WaivedCount, ob.OpenCount)
		if len(ob.Blockers) > 0 {
			b.WriteString("### Open Blockers\n\n")
			for _, bl := range ob.Blockers {
				fmt.Fprintf(&b, "- `%s` (%s): %s (`%s`)\n", bl.ID, bl.Family, bl.Label, bl.Source)
			}
			b.WriteByte('\n')
		}
	}

	return b.String(), nil
}
