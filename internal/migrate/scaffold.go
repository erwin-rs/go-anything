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
	"strings"
	"time"
)

// InitOptions configures scaffolding a new Go migration workspace powered by
// Laravel for Go (or an explicit pure-Go escape-hatch profile).
type InitOptions struct {
	Root         string
	TargetDir    string // relative to Root, default "go-app" (or "." when empty and explicitly requested)
	Profile      string // laravel-fullstack (default), laravel-api, laravel-worker, laravel-cli, laravel-package, go-library, go-minimal
	Database     string // postgres (default), sqlite, mysql, none
	AppID        string // valid unit/app ID, defaults to sanitized directory basename
	LegacyURL    string // optional upstream URL for Strangler Fig proxy (e.g. http://127.0.0.1:3000)
	RunLaravel   bool   // invoke `laravel new <dir> --go` when true and CLI is available
	SkipScaffold bool   // only create migration workspace files (DECISIONS.md, MAP.md, GLOSSARY.md, RULES.md, migration-app.json)
}

// InitResult reports every file created and the next command for the agent.
type InitResult struct {
	App            string   `json:"app"`
	Profile        Profile  `json:"profile"`
	TargetDir      string   `json:"target_dir"`
	Database       string   `json:"database"`
	LaravelCLIUsed bool     `json:"laravel_cli_used"`
	CreatedFiles   []string `json:"created_files"`
	NextSteps      []string `json:"next_steps"`
}

// Init scaffolds a migration workspace and (by default) bootstraps the target
// Laravel for Go project structure, ADRs, MAP.md, GLOSSARY.md, RULES.md, and
// Strangler Fig wiring guidance.
func Init(ctx context.Context, opts InitOptions) (InitResult, error) {
	if err := ctx.Err(); err != nil {
		return InitResult{}, err
	}
	project, err := openProject(cmp.Or(opts.Root, "."))
	if err != nil {
		return InitResult{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	profileID := cmp.Or(opts.Profile, "laravel-fullstack")
	profile, ok := LookupProfile(profileID)
	if !ok {
		return InitResult{}, fmt.Errorf("unknown profile %q (valid: laravel-fullstack, laravel-api, laravel-worker, laravel-cli, laravel-package, go-library, go-minimal)", profileID)
	}
	dbDriver := cmp.Or(strings.ToLower(strings.TrimSpace(opts.Database)), "postgres")
	switch dbDriver {
	case "postgres", "sqlite", "mysql", "none":
	default:
		return InitResult{}, fmt.Errorf("unsupported database %q (expected postgres, sqlite, mysql, or none)", dbDriver)
	}

	targetRel, err := localPath(cmp.Or(opts.TargetDir, "go-app"))
	if err != nil {
		return InitResult{}, fmt.Errorf("target dir: %w", err)
	}
	appID := opts.AppID
	if appID == "" {
		appID = sanitizeID(filepath.Base(project.Name()))
	}
	if !validID(appID) {
		return InitResult{}, fmt.Errorf("invalid app ID %q", appID)
	}

	result := InitResult{
		App:       appID,
		Profile:   profile,
		TargetDir: filepath.ToSlash(targetRel),
		Database:  dbDriver,
	}

	// Optionally invoke the official `laravel new <dir> --go` CLI if requested and available.
	targetAbs := filepath.Join(project.Name(), targetRel)
	if !opts.SkipScaffold && profile.UsesLaravelGo && profile.ID != "laravel-package" {
		if opts.RunLaravel {
			laravelBin, err := findLaravelCLI()
			if err != nil {
				return InitResult{}, fmt.Errorf("laravel CLI not found (%w); install with `curl -fsSL https://laravel.com/install.sh | sh` or re-run without --run-laravel to generate migration workspace files only", err)
			}
			if _, statErr := os.Stat(targetAbs); statErr == nil {
				return InitResult{}, fmt.Errorf("target directory %q already exists; choose a fresh directory or pass --skip-scaffold", targetRel)
			}
			cmd := exec.CommandContext(ctx, laravelBin, "new", targetRel, "--go")
			cmd.Dir = project.Name()
			configureProcessGroup(cmd)
			if out, err := cmd.CombinedOutput(); err != nil {
				return InitResult{}, fmt.Errorf("laravel new %s --go: %w\n%s", targetRel, err, string(out))
			}
			result.LaravelCLIUsed = true
			result.CreatedFiles = append(result.CreatedFiles, filepath.ToSlash(targetRel)+"/")
		}
	}

	// Always create the persistent agent-first migration workspace under migration/
	// without overwriting any existing user decisions or rules.
	migDir := filepath.Join(project.Name(), "migration")
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		return InitResult{}, err
	}
	now := time.Now().Format("2006-01-02")
	writeIfMissing := func(rel, content string) error {
		abs := filepath.Join(project.Name(), filepath.FromSlash(rel))
		if _, err := os.Stat(abs); err == nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			return err
		}
		result.CreatedFiles = append(result.CreatedFiles, rel)
		return nil
	}

	decisions := fmt.Sprintf(`# Migration Decisions (ADRs) — %s

## ADR-001: Target Go Architecture
Status: accepted (%s)
Context: Migrating %q to Go with agent-first parity verification.
Decision: Target profile %q (%s), Go %s+, database driver %q, target directory %q.
Consequences:
- Uses %s.
- All migrated units must pass go-anything parity gates and obligation checks before lift.

## ADR-002: Strangler Fig & Cutover Strategy
Status: accepted (%s)
Context: Keep the legacy system runnable and verifiable throughout migration.
Decision: Mount github.com/erwin-rs/go-anything/laravel in bootstrap/app.go during migration to proxy unmigrated routes to %s, guard ported units behind go.laravel.com/feature flags, and remove the companion package cleanly during go-anything app lift.
Consequences:
- Fallback rate decreases monotonically to 0%%.
- Lift generates permanent laraveltest feature tests in tests/feature/parity_test.go.
`, appID, now, appID, profile.ID, profile.Title, profile.MinGoVersion, dbDriver, result.TargetDir,
		strings.Join(profile.KeySubsystems, ", "),
		now, cmp.Or(opts.LegacyURL, "the legacy upstream"))

	mapDoc := fmt.Sprintf(`# Migration Map — %s

- **Profile**: %s (Laravel for Go: %v)
- **Target directory**: %s
- **Database**: %s
- **Plan file**: migration-app.json

## Units & Multi-Agent Claims

| Wave | Unit ID | Scope / Paths | State | Claimed By | Gate |
| --- | --- | --- | --- | --- | --- |
| 1 | (run go-anything analyze to populate) | - | open | - | pending |

> Claim rule: Before editing a unit, record your agent/session ID and UTC timestamp here. Claims older than 2 hours without checkpoint renewal are treated as lapsed.
`, appID, profile.ID, profile.UsesLaravelGo, result.TargetDir, dbDriver)

	glossary := fmt.Sprintf(`# Domain Glossary — %s

Map legacy terms, routes, database tables, and concepts to their idiomatic Laravel for Go identifiers so every unit and agent uses consistent naming.

| Legacy Term / Path / Table | Laravel for Go Package / Type / Route | Notes |
| --- | --- | --- |
| (example) /api/users | handlers/users + models.User (routes/api.go) | Resource routes |
`, appID)

	rulesDoc := `# Migration Rules

Every time the user corrects how a ported unit should behave, record it with:

` + "```sh\ngo-anything rules --add \"<one-sentence rule>\"\n```" + `

Agents must read this file before implementing any unit.
`

	if err := writeIfMissing("migration/DECISIONS.md", decisions); err != nil {
		return InitResult{}, err
	}
	if err := writeIfMissing("migration/MAP.md", mapDoc); err != nil {
		return InitResult{}, err
	}
	if err := writeIfMissing("migration/GLOSSARY.md", glossary); err != nil {
		return InitResult{}, err
	}
	if err := writeIfMissing("migration/RULES.md", rulesDoc); err != nil {
		return InitResult{}, err
	}

	// Write a migration metadata manifest for tools (analyze, obligations, lift, next).
	meta := map[string]any{
		"version":         1,
		"app":             appID,
		"profile":         profile.ID,
		"uses_laravel_go": profile.UsesLaravelGo,
		"target_dir":      result.TargetDir,
		"database":        dbDriver,
		"legacy_url":      opts.LegacyURL,
		"created_at":      now,
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return InitResult{}, err
	}
	if err := writeIfMissing("migration/config.json", string(metaBytes)+"\n"); err != nil {
		return InitResult{}, err
	}

	// Provide a starter Strangler Fig wiring snippet when Laravel Go is selected.
	if profile.UsesLaravelGo {
		snippet := fmt.Sprintf(`# Laravel for Go Strangler Fig Wiring

1. Ensure the target app exists (run `+"`%s`"+` if not yet scaffolded).
2. Read the app's version-matched framework docs before coding:
   `+"```sh\n   cd %s && .agents/skills/writing-laravel-go-apps/scripts/docs-path.sh\n   ```"+`
3. Install the official migration companion package inside %s:
   `+"```sh\n   go get github.com/erwin-rs/go-anything/laravel\n   ```"+`
4. Register it in `+"`%s/bootstrap/app.go`"+` inside `+"`laravel.Options.Packages`"+`:
   `+"```go\n   goanything.New(func(cfg *goanything.Config) {\n       cfg.LegacyURL = %q // or set GO_ANYTHING_LEGACY_URL in .env\n       cfg.ShadowEnabled = false // toggle via GO_ANYTHING_SHADOW=true\n   })\n   ```"+`
5. Once every unit passes `+"`go-anything app gate`"+` and `+"`go-anything obligations --check`"+`, run `+"`go-anything app lift`"+` to remove the companion package and emit permanent `+"`laraveltest`"+` tests.
`, strings.ReplaceAll(profile.ScaffoldCommand, "<dir>", result.TargetDir), result.TargetDir, result.TargetDir, result.TargetDir, cmp.Or(opts.LegacyURL, "http://127.0.0.1:3000"))
		if err := writeIfMissing("migration/LARAVEL_GO_SETUP.md", snippet); err != nil {
			return InitResult{}, err
		}
	}

	result.NextSteps = []string{
		"go-anything analyze --root .",
		"go-anything obligations --root . --sync",
		"Complete grill-me decisions in migration/DECISIONS.md",
	}
	if profile.UsesLaravelGo && !result.LaravelCLIUsed {
		result.NextSteps = append(result.NextSteps, strings.ReplaceAll(profile.ScaffoldCommand, "<dir>", result.TargetDir))
	}
	result.NextSteps = append(result.NextSteps, "go-anything app status --root .")

	return result, nil
}

func findLaravelCLI() (string, error) {
	if p, err := exec.LookPath("laravel"); err == nil {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		for _, candidate := range []string{
			filepath.Join(home, ".laravel", "bin", "laravel"),
			filepath.Join(home, ".agents", "bin", "laravel"),
		} {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", errors.New("laravel executable not found on PATH, ~/.laravel/bin, or ~/.agents/bin")
}

func sanitizeID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case 'a' <= r && r <= 'z', '0' <= r && r <= '9':
			b.WriteRune(r)
		case (r == '-' || r == '_' || r == ' ' || r == '.') && b.Len() > 0:
			if !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "migrated-app"
	}
	return out
}
