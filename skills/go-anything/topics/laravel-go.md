# Laravel for Go (`go.laravel.com`, Go 1.27+) Migration Guide

Laravel for Go is the first-class default architecture for `go-anything` migrations covering web apps, APIs, full-stack sites, workers, durable workflows, scheduled routines, and stateful CLI apps.

## 1. Always Read Version-Matched Docs First

Laravel for Go (`0.x`) evolves rapidly. Never guess APIs from memory:
1. Inside a scaffolded Laravel for Go app, run:
   ```sh
   .agents/skills/writing-laravel-go-apps/scripts/docs-path.sh
   ```
   Read `<docs>/documentation.md` and the exact topic guide for every subsystem you touch.
2. Read the target app's root `AGENTS.md` and load the relevant bundled skills in `.agents/skills/`:
   - `writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`, `inertia-frontend`, `upgrading-laravel-go`.
3. Use Context7 MCP (`/laravel/go-framework`) when available and Go 1.27 guidelines (`use-modern-go`: `encoding/json/v2`, `uuid`, `strings.CutLast`, `errors.AsType`, `sync.WaitGroup.Go`, `omitzero`).

## 2. Structural Conventions

- **Module name**: `laravel new <dir> --go` always sets `module app` in `go.mod` so local imports start with `app/` (e.g. `app/models`, `app/handlers/notes`, `app/services`).
- **Explicit registration**: Laravel for Go does not auto-scan directories. Always register:
  - Routes in `routes/web.go`, `routes/api.go`, `routes/channels.go`
  - Migrations in `database/migrations/migrations.go` (`All`)
  - Jobs in `jobs/jobs.go` (`All`)
  - Listeners in `listeners/listeners.go` (`All`) — forgetting a listener fails silently!
  - Workflows in `workflows/workflows.go` (`All`)
  - Commands in `commands/commands.go` (`All`) and schedule in `commands/schedule.go`
  - Feature flags in `features/` registered via `bootstrap/app.go`
- **Handlers**: Keep resource handler packages lean (`handlers/posts/posts.go` with `Index`, `Show`, `Store`, `Update`, `Destroy`). Put reusable business actions in `actions/` and shared stateless clients in `services/services.go` (`services.From(ctx)`).
- **Standard `net/http` escape hatch**: Mount existing `http.Handler` middleware/endpoints with `route.Handle(...)` (leaves request body unread).
- **Testing**: Write feature tests in `tests/feature/` using `tests.New(t)` (`laraveltest.RefreshDatabase`, `AssertJSON`, `AssertInertia`, `AssertDatabaseHas`, `TravelTo`, `mailtest`, `queuetest`, `httpclienttest`, `workflowtest`, `aitest`). Run `go test -race ./...`, `go vet ./...`, and (for frontends) `npm run types:check && npm run check`.
- **Single-binary production deploy**: `npm run build && go build -o app .` (set `APP_ENV=production`, `APP_DEBUG=false`, `SERVER_HOST=0.0.0.0`, run `./app migrate --force`, or deploy directly to Laravel Cloud).
