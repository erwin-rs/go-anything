package migrate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erwin-rs/go-anything/skills/go-anything"
)

func TestPhase4AgentOSBenchReportAndLift(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh fixtures")
	}

	// 1. Progressive topics exist and load cleanly.
	topics := skill.Topics()
	if len(topics) < 8 {
		t.Fatalf("expected >=8 embedded explain topics, got %v", topics)
	}
	for _, topic := range []string{"laravel-go", "whole-app", "strangler-fig", "lang/js-ts", "lang/python", "lang/php-laravel"} {
		body, err := skill.Topic(topic)
		if err != nil || len(body) < 100 {
			t.Fatalf("Topic(%q) failed: %v (len %d)", topic, err, len(body))
		}
	}

	// 2. Doctor, TrapSuite, Setup, Rules, Next progression.
	root := t.TempDir()
	doc := Doctor(t.Context(), root)
	if len(doc.Checks) < 5 {
		t.Fatalf("unexpected doctor report: %+v", doc)
	}
	if len(TrapSuite()) < 8 {
		t.Fatalf("expected rich trap suite")
	}
	if httpSeq, err := TrapHTTPSequence("/api/notes"); err != nil || !strings.Contains(httpSeq, "/api/notes/") {
		t.Fatalf("TrapHTTPSequence: %v %s", err, httpSeq)
	}

	setupRes, err := Setup(root, false, false)
	if err != nil || len(setupRes.InstalledPaths) < 8 {
		t.Fatalf("Setup failed: %+v (%v)", setupRes, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".agents", "skills", "go-anything", "SKILL.md")); err != nil {
		t.Fatalf("Setup did not write SKILL.md: %v", err)
	}

	// Initial Next should recommend init/analyze.
	step, err := Next(t.Context(), root, "")
	if err != nil || step.Stage != "init" {
		t.Fatalf("expected init next step, got %+v (%v)", step, err)
	}

	if _, err := Init(t.Context(), InitOptions{
		Root:      root,
		TargetDir: "laravel-app",
		Profile:   "laravel-api",
		Database:  "sqlite",
	}); err != nil {
		t.Fatal(err)
	}
	rulesRes, err := AddRule(root, "Always return [] instead of null for empty lists.")
	if err != nil || len(rulesRes.Rules) != 1 {
		t.Fatalf("AddRule failed: %+v (%v)", rulesRes, err)
	}

	// Build a minimal passing whole-app plan with an HTTP probe observation to test Bench, Report, and Lift!
	writeFile(t, root, "run.sh", []byte("#!/bin/sh\nprintf '[{\"status\":200,\"body_base64\":\"b2s=\"}]\\n'\n"), 0o700)
	unitManifest := manifest{
		Version: 1,
		Unit:    "api",
		Cases: []scenario{{
			ID:        "list-notes",
			Stdin:     `{"requests":[{"method":"GET","path":"/api/notes"}]}`,
			Baseline:  commandSpec{Argv: []string{"./run.sh"}},
			Candidate: commandSpec{Argv: []string{"./run.sh"}},
		}},
	}
	writeJSON(t, root, "checks/api.json", unitManifest)
	intManifest := unitManifest
	intManifest.Unit = "full"
	writeJSON(t, root, "checks/full.json", intManifest)
	writeJSON(t, root, DefaultPlan, appPlan{
		Version:     1,
		App:         "notes",
		Units:       []appUnit{{ID: "api", Manifest: "checks/api.json"}},
		Integration: appUnit{ID: "full", Manifest: "checks/full.json"},
	})

	if _, err := VerifyApp(t.Context(), root, DefaultPlan); err != nil {
		t.Fatalf("VerifyApp: %v", err)
	}
	if _, err := SyncObligations(t.Context(), root, DefaultPlan); err != nil {
		t.Fatalf("SyncObligations: %v", err)
	}

	// Benchmark + Report
	br, err := Benchmark(t.Context(), root, "checks/api.json", 3)
	if err != nil || len(br.Cases) != 1 || br.Cases[0].Baseline.Iterations != 3 {
		t.Fatalf("Benchmark failed: %+v (%v)", br, err)
	}
	md, err := GenerateReport(t.Context(), root, DefaultPlan)
	if err != nil || !strings.Contains(md, "Performance Benchmarks") || !strings.Contains(md, "notes") {
		t.Fatalf("GenerateReport unexpected: %s (%v)", md, err)
	}

	// Lift with fallback journal entry must block!
	writeFile(t, root, ".go-anything/fallback-journal.jsonl", []byte(`{"method":"GET","path":"/legacy-only"}`+"\n"), 0o600)
	blockedLift, err := LiftApp(t.Context(), LiftOptions{Root: root, Plan: DefaultPlan, SkipGoChecks: true})
	if err != nil || blockedLift.Ready || len(blockedLift.Blockers) == 0 {
		t.Fatalf("expected lift to refuse non-empty fallback journal, got %+v (%v)", blockedLift, err)
	}
	_ = os.Remove(filepath.Join(root, ".go-anything", "fallback-journal.jsonl"))

	// Clean lift emits permanent laraveltest file + cutover.sh!
	lifted, err := LiftApp(t.Context(), LiftOptions{
		Root:         root,
		Plan:         DefaultPlan,
		EmitTests:    true,
		WriteCutover: true,
		SkipGoChecks: true,
	})
	if err != nil || !lifted.Ready || lifted.EmittedTestCount != 2 || lifted.CutoverScript == "" {
		t.Fatalf("expected successful lift, got %+v (%v)", lifted, err)
	}
	testCode, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(lifted.EmittedTestFile)))
	if err != nil || !strings.Contains(string(testCode), `client.Get("/api/notes").AssertStatus(200)`) {
		t.Fatalf("generated laraveltest file invalid:\n%s (%v)", testCode, err)
	}
	cutover, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(lifted.CutoverScript)))
	if err != nil || !strings.Contains(string(cutover), "Laravel Cloud") {
		t.Fatalf("cutover.sh missing expected content:\n%s (%v)", cutover, err)
	}
}
