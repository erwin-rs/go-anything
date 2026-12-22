package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesMigrationWorkspaceAndRosettaStone(t *testing.T) {
	root := t.TempDir()
	res, err := Init(t.Context(), InitOptions{
		Root:      root,
		TargetDir: "laravel-app",
		Profile:   "laravel-api",
		Database:  "sqlite",
		LegacyURL: "http://127.0.0.1:3000",
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if !res.Profile.UsesLaravelGo || res.Profile.ID != "laravel-api" || res.Database != "sqlite" {
		t.Fatalf("unexpected init result: %+v", res)
	}
	for _, rel := range []string{
		"migration/DECISIONS.md",
		"migration/MAP.md",
		"migration/GLOSSARY.md",
		"migration/RULES.md",
		"migration/config.json",
		"migration/LARAVEL_GO_SETUP.md",
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || len(data) == 0 {
			t.Fatalf("missing generated file %s: %v", rel, err)
		}
	}
	decisions, _ := os.ReadFile(filepath.Join(root, "migration", "DECISIONS.md"))
	if !strings.Contains(string(decisions), "laravel-api") || !strings.Contains(string(decisions), "github.com/erwin-rs/go-anything/laravel") {
		t.Fatalf("DECISIONS.md missing Laravel Go references:\n%s", decisions)
	}

	// Verify Rosetta Stone lookups across ecosystems.
	for _, tc := range []struct {
		eco, pkg, wantFit string
	}{
		{"JavaScript", "express", "builtin"},
		{"JavaScript", "next", "builtin"},
		{"JavaScript", "ai", "builtin"},
		{"Python", "fastapi", "builtin"},
		{"Python", "celery", "builtin"},
		{"PHP", "laravel/framework", "builtin"},
		{"Ruby", "rails", "builtin"},
	} {
		m, ok := MatchDependency(tc.eco, tc.pkg)
		if !ok || m.Fit != tc.wantFit {
			t.Fatalf("MatchDependency(%s, %s) = %+v (%v), want fit %s", tc.eco, tc.pkg, m, ok, tc.wantFit)
		}
	}
}
