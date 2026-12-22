# Go Anything

![Go Anything. Migrate code to Go with a coding agent and verify the result.](docs/assets/cover.webp)

Go Anything is an open-source, **agent-first migration engine**, MCP server, modular skill suite, and official **Laravel for Go** companion package for migrating backends, APIs, frontends, workers, routines, CLIs, and whole applications to **Go 1.27+ powered by [Laravel for Go](https://laravel.com/go/docs/installation)**.

Give a coding agent any codebase to migrate to Go. Go Anything analyzes frameworks, routes, database tables, jobs, and dependencies against Laravel for Go, scaffolds the migration workspace, mounts a **Strangler Fig Front Door** (`github.com/erwin-rs/go-anything/laravel`) with feature-flag kill switches and shadow mirroring, verifies HTTP/DB/browser/side-effect parity with reproducible evidence, tracks obligations to zero blockers, benchmarks performance, and lifts the finished app into a standalone production Laravel for Go binary with permanent `laraveltest` regression tests.

[Project site](https://erwin-rs.github.io/go-anything/) · [Migration workflow](https://erwin-rs.github.io/go-anything/workflow/) · [Reproducible tests](https://erwin-rs.github.io/go-anything/verification/) · [Español](https://erwin-rs.github.io/go-anything/es/) · [Laravel for Go Docs](https://laravel.com/go/docs/installation)

## Why Laravel for Go (`go.laravel.com`)?

When agents migrate real applications to bare `net/http`, they reinvent routing, validation, sessions, CSRF, auth, ORM/migrations, queues, durable workflows, scheduling, frontend bundling, and testing on every rewrite. **Laravel for Go** (Go 1.27+, built directly on `net/http`) gives coding agents a single idiomatic, predictable full-stack architecture — complete with `AGENTS.md`, 8 official skills, offline version-matched docs (`docs-path.sh`), Inertia v3 + React + Tailwind v4 + Vite Plus, PostgreSQL/SQLite/MySQL migrations, `go.laravel.com/feature`, `go.laravel.com/workflow`, `go.laravel.com/ai`, and `laraveltest`.

Supported target profiles (`go-anything init --list-profiles`):
- **`laravel-fullstack`** *(default)* — Web apps, SaaS, frontend + backend (Inertia v3 + React + Tailwind v4 + Vite Plus or `resources/views/`)
- **`laravel-api`** — Stateless REST/JSON APIs, microservices, webhooks, AI services
- **`laravel-worker`** — Queues, cron routines, daemons, bots, durable multi-step `workflows/`
- **`laravel-cli`** — Console applications with flags, prompts, tables, progress bars, and `laraveltest.Command`
- **`laravel-package`** — Reusable `laravel.Package` Go modules
- **`go-library` / `go-minimal`** — Explicit escape hatches for third-party importable Go libraries (which cannot use module name `app`) or zero-dependency micro-utilities

## Quick Start with a Coding Agent

Install Go **1.27+**, the [Laravel CLI](https://laravel.com/go/docs/installation#installing-the-laravel-cli), and `go-anything`:

```sh
go install github.com/erwin-rs/go-anything/cmd/go-anything@latest
go-anything doctor
go-anything setup --global
```

Open your legacy project with your coding agent (Claude Code, Codex, Antigravity, Cursor, OpenCode) and prompt:

> Run `go-anything doctor` and `go-anything skill`. Analyze this project with `go-anything analyze`, grill me on architectural decisions (`migration/DECISIONS.md`), scaffold a Laravel for Go migration workspace with `go-anything init`, lock baseline contracts, port unit by unit behind the Strangler Fig front door, and verify every unit, obligation, and integration check until `go-anything app lift` passes.

**Always read current version-matched docs:** inside every Laravel for Go project, run `.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh` to load offline docs matching your exact `go.laravel.com` version, and optionally configure [Context7 MCP](https://context7.com/docs/installation) (`/laravel/go-framework`).

## Official Laravel for Go Companion Package (`github.com/erwin-rs/go-anything/laravel`)

During an incremental migration, install the official `laravel.Package` inside your Laravel for Go app (`bootstrap/app.go`):

```go
import (
	laravel "go.laravel.com"
	goanything "github.com/erwin-rs/go-anything/laravel"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			goanything.New(func(cfg *goanything.Config) {
				cfg.LegacyURL = "http://127.0.0.1:3000" // or GO_ANYTHING_LEGACY_URL
				cfg.Units = []goanything.Unit{
					{ID: "notes-api", Prefixes: []string{"/api/notes"}, EnabledByDefault: true},
				}
				cfg.ShadowEnabled = true // or GO_ANYTHING_SHADOW=true
			}),
		},
		Routes: laravel.Routes{Web: routes.Web, API: routes.API, Health: "/up"},
	}
}
```

- **All-Method Strangler Fig Proxy**: Proxies unmatched `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS`, and `HEAD` requests transparently to `LegacyURL` while recording `.go-anything/fallback-journal.jsonl`.
- **Feature-Flag & Env Kill Switches**: Roll out or roll back any migrated unit at runtime via `go.laravel.com/feature` (`go_anything.unit.<id>`) or `GO_ANYTHING_UNIT_<ID>=legacy`.
- **Shadow Mirroring**: Asynchronously mirrors safe requests to legacy and writes divergences to `.go-anything/shadow/mismatches.jsonl`.
- **Console Commands**: `laravel go-anything:status --json` and `laravel go-anything:fallbacks --json`.
- **Clean Removal on Lift**: `go-anything app lift --emit-tests --write-cutover` verifies 0% fallback and 0 open obligations, runs `gofmt` / `go vet` / `go test -race ./...`, generates permanent `tests/feature/parity_generated_test.go` (`laraveltest`), and writes `migration/cutover.sh`.

## Full Command Surface

| Phase | Commands | Purpose |
| :--- | :--- | :--- |
| **Discover & Plan** | `doctor`, `analyze`, `init`, `obligations`, `explain <topic>` | Verify toolchain, detect frameworks/routes/tables/jobs/Rosetta Stone fit, scaffold ADRs & `MAP.md`, track obligations, read progressive language trap guides. |
| **Record & Lock** | `record-traffic`, `capture`, `app capture`, `contract --write` | Auto-record live proxy traffic into `probe-http` fixtures, run deterministic double-captures (Manifest v1 & v2), lock immutable SHA-256 baseline contracts. |
| **Verify Parity** | `probe-http` v2, `probe-db`, `probe-browser`, `effects`, `fuzz --traps` | Standard servers (`PORT`/`SERVER_PORT` + `--ready /up`), response bindings (`{{var}}`), multipart uploads, normalizers (`uuid`, `rfc3339`, `csrf`, `laravel_cookie`, `json_semantic`), SQLite/Postgres snapshots, headless Chrome DOM/SEO, outbound HTTP/SMTP/FS sinks, and cross-language trap suites. |
| **Diagnose & Ship** | `diff [--redact]`, `compare`, `gate`, `app gate`, `app verify`, `next`, `rules`, `bench`, `report`, `app lift` | Actionable JSONPath/HTTP/unified diffs + root-cause grouping, deterministic next-step guidance, persistent `RULES.md`, latency/binary benchmarks, PR Markdown reports, and whole-app lift. |

Evidence lives in `.go-anything/<unit>/` (with automatic backward-compatible reads from legacy `.anything-go/` captures).

| Gate exit code | Meaning |
| --- | --- |
| `0` | Every recorded case matches (and any contract lock holds). |
| `1` | At least one recorded case differs (`go-anything diff` shows exact root cause). |
| `2` | Validation failed (missing/stale evidence, manifest drift, or execution error). |

## Checked End-to-End Examples

All examples run in isolated temporary directories, inject deliberate regressions to prove the gate catches them, and verify standalone Go execution with `PATH=/nonexistent`:

| Example | Run | What It Proves |
| --- | --- | --- |
| **[Node.js API & Web -> Laravel for Go](examples/express-to-laravel-go)** | `./examples/express-to-laravel-go/verify.sh` | Real **Laravel for Go (`go.laravel.com v0.4.0`)** target, `analyze`, Manifest v2 normalizers (`uuid`, `rfc3339`, `json_semantic`), `probe-http` v2 (`--ready /up`, `Content-Type` headers, `{{note_id}}` CRUD bindings), `contract --write`, `bench`, `report`, JSONPath `diff`, `app lift --emit-tests --write-cutover`, `laraveltest` feature tests, and standalone binary without Node.js. |
| [Python CLI -> Go](examples/python-to-go) | `./examples/python-to-go/demo.sh` | Stdout, stderr, stable nonzero exit, opt-in, rollback, and standalone Go binary. |
| [Node.js notes website -> Go](examples/notes-app-to-go) | `./examples/notes-app-to-go/verify.sh` | Ordered units, stateful integration, and standalone Go binary. |
| [Node.js HTTP service -> Go](examples/node-http-to-go) | `./examples/node-http-to-go/verify.sh` | Loopback status, headers, binary response bytes, and probe failure rejection. |

## MCP Server

Connect any local stdio MCP client (`--allow-exec` enables `capture`, `app_capture`, and `app_verify`; without it the server is strictly read-only):

```sh
codex mcp add go-anything -- go-anything mcp --root /absolute/path/to/project --allow-exec
```

- **Resources**: `go-anything://workflow/skill` plus every progressive topic (`go-anything://docs/laravel-go`, `strangler-fig`, `whole-app`, `frontends`, `databases`, `lang/js-ts`, `lang/python`, `lang/php-laravel`, `lang/ruby-rails`, `lang/jvm-dotnet`).
- **Read-only tools**: `inventory`, `analyze`, `obligations_check`, `next`, `rules`, `doctor`, `compare`, `diff`, `gate`, `contract`, `app_status`, `app_gate`.
- **Execution tools (`--allow-exec`)**: `capture`, `app_capture`, `app_verify`.

## Inicio rápido en español

Instalá Go 1.27+, la [Laravel CLI](https://laravel.com/go/docs/installation#installing-the-laravel-cli) y `go-anything`, y pedile a tu agente de código:

> Corré `go-anything doctor` y `go-anything skill`. Analizá este proyecto con `go-anything analyze`, haceme las preguntas de arquitectura (`migration/DECISIONS.md`), inicializá el destino sobre **Laravel for Go** (`go-anything init`), bloqueá los contratos baseline, migrando unidad por unidad con Strangler Fig hasta pasar `go-anything app gate`, `go-anything obligations --check` y `go-anything app lift`.

## License and Acknowledgments

MIT License ([LICENSE](LICENSE)). Built for Go 1.27+ and [Laravel for Go](https://laravel.com/go/docs/installation). Inspired by [Rust Anything](https://github.com/erkamyaman/rust-anything) and [REA](https://github.com/morluto/rea). MCP server powered by the [official Go SDK](https://github.com/modelcontextprotocol/go-sdk).
