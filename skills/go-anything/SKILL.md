---
name: go-anything
description: Agent-first migration engine to port backends, APIs, frontends, workers, routines, CLIs, or entire applications to Go powered by Laravel for Go (go.laravel.com, Go 1.27+). Use for analyzing a legacy repo, grilling architectural decisions, scaffolding Laravel for Go with a Strangler Fig front door, verifying HTTP/DB/browser/side-effect parity, tracking obligations, benchmarking, and lifting to a standalone production Go app.
---

# Migrate Anything to Go (Powered by Laravel for Go)

**Default target architecture: [Laravel for Go](https://laravel.com/go/docs/installation) (`go.laravel.com`, Go 1.27+).**
Use Laravel for Go for web apps, APIs, full-stack sites, workers/queues/workflows, scheduled routines, and stateful CLI apps. Only choose `go-library` or `go-minimal` when migrating an importable third-party Go library (cannot use module name `app`) or when the user explicitly opts out of a framework.

## Progressive-Disclosure Topics (`go-anything explain <topic>`)

Load only the guides relevant to your current step (also available as MCP resources `go-anything://docs/<topic>`):
- `go-anything explain laravel-go` — Laravel for Go 0.x architecture, `docs-path.sh` offline version-matched docs, Context7 `/laravel/go-framework`, and Go 1.27 idioms.
- `go-anything explain whole-app` — Grill-me interview (`DECISIONS.md`), multi-agent claims (`MAP.md`), `GLOSSARY.md`, `RULES.md`, `HANDOFF.md`, and independent review gates.
- `go-anything explain strangler-fig` — `github.com/erwin-rs/go-anything/laravel` proxy, `go.laravel.com/feature` kill switches, shadow mirroring, and `app lift`.
- `go-anything explain frontends` — React/Next/Vue/Blade/Jinja -> Inertia v3 + React + Tailwind v4 + Vite Plus (or `resources/views/`) + `probe-browser`.
- `go-anything explain databases` — Postgres/SQLite/MySQL migrations, `RefreshDatabase`, factories, and `probe-db` parity.
- Language trap guides (read before porting from that language!):
  `lang/js-ts`, `lang/python`, `lang/php-laravel`, `lang/ruby-rails`, `lang/jvm-dotnet`.

## Golden Workflow

1. **Check Environment & Docs First**
   - Run `go-anything doctor` to verify Go 1.27+, `laravel` CLI, Node.js, DB tools, and headless Chrome.
   - Recommend Context7 MCP (`/laravel/go-framework`) for live version-specific docs; inside any `laravel new --go` app, ALWAYS run `.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh` to read the exact bundled docs for the installed `go.laravel.com` version, plus its `AGENTS.md` and `.agents/skills/*`.
2. **Analyze & Grill Before Coding**
   - Run `go-anything analyze --root .` to discover frameworks, routes, tables, commands, jobs, pages, env vars, and Rosetta Stone Laravel Go fit (`builtin` / `exact` / `partial` / `unknown`).
   - Run `go-anything init --profile <profile> --database <db>` (add `--run-laravel` to invoke `laravel new --go`).
   - Interview the user through `open_decisions` and record settled ADRs in `migration/DECISIONS.md`. Wait for user sign-off on profile, DB engine, frontend strategy, equivalence bar, and cutover mode.
3. **Seed Obligations & Lock Baseline**
   - Run `go-anything obligations --sync` to populate `.go-anything/obligations.json`.
   - Record baseline behavior BEFORE rewriting: `go-anything app capture --side baseline` (or `record-traffic` against the running legacy app to auto-generate `probe-http` v2 sequences).
   - Lock the baseline contract with `go-anything contract --write` for each unit.
4. **Mount Strangler Fig & Port Wave by Wave**
   - Register `github.com/erwin-rs/go-anything/laravel` in `bootstrap/app.go` so the Laravel Go app acts as Front Door from day 1, proxying unmigrated routes (all HTTP methods) to legacy and gating migrated units behind `go.laravel.com/feature` kill switches.
   - Run `go-anything rules` before editing any unit; whenever the user corrects behavior, immediately record it via `go-anything rules --add "<rule>"`.
   - Use `go-anything next --json` to pick the next unit. Port faithfully first, then run `capture --side candidate`, `diff` (inspect JSONPath/HTTP/unified diffs & root-cause groups), `gate`, `probe-db`, `probe-browser`, and `effects` as applicable.
   - Run `go-anything fuzz --traps` to add cross-language edge cases (UTF-8, `nil` vs `[]`, HTML escape, trailing slashes, RE2, ints/floats).
5. **Independent Review, Benchmark & Lift**
   - Before marking a unit or app done, have a fresh agent review the ported code against the original for silent defaults, swallowed errors, or untested paths.
   - Run `go-anything bench` + `go-anything report` to record latency/size/memory evidence.
   - Run `go-anything app gate` AND `go-anything obligations --check`.
   - **Never weaken a contract or waive an obligation yourself**: waivers (`--waive`) and family attestations (`--attest`) require explicit human confirmation and reason.
   - Run `go-anything app lift --emit-tests --write-cutover`: verifies 0% fallback, 0 blockers, `gofmt`/`go vet`/`go test -race ./...`, removes Strangler Fig scaffolding, emits permanent `laraveltest` tests in `tests/feature/parity_test.go`, and creates `migration/cutover.sh`.
