# Frontend & Database Migration Guides

## Frontend Strategies in Laravel for Go
1. **React / Next.js / SPA -> Inertia v3 + React + TypeScript + Tailwind v4 + Vite Plus (Recommended)**
   - Move React page components directly into `resources/js/pages/` and reusable UI components into `resources/js/components/`.
   - Replace client-side data fetching boilerplate with typed `inertia.RenderPage` / `inertia.Render` props, deferred props (`<WhenVisible>`), shared props (`bootstrap/app.go`), and Inertia `<Form>` / `useForm`.
   - Preserve SEO & fast initial paint by enabling `INERTIA_SSR=true` (`npm run build:ssr`) and using `go.laravel.com/head` (`WithHead`) for titles, canonical URLs, OpenGraph, and JSON-LD.
   - Replace polling or Socket.IO live dashboards with Inertia `usePoll` or `LiveOn` + Reverb WebSockets.
2. **Server-Rendered Templates (Blade, Jinja2, ERB, EJS, Handlebars) -> `resources/views/`**
   - Port HTML templates to Go `html/template` under `resources/views/` (embedded via `resources/resources.go` into the single binary).
   - Keep exact form actions, `_method` spoofing, and CSRF fields (`csrfField`).
3. **Verification**: Run `go-anything probe-browser` against baseline and Laravel Go to compare rendered `<title>`, `<meta>`, canonical link, normalized DOM text, and JS-hydrated assertions (`check_text`). Run `npm run types:check && npm run check`.

## Database Migration & Parity
1. **Default to PostgreSQL** (`DATABASE_URL=postgres://...`), or switch `bootstrap/app.go` Drivers to `go.laravel.com/db/sqlite` / `go.laravel.com/db/mysql` when matching an existing target DB.
2. Write **forward-only migrations** in `database/migrations/` registered in `migrations.All`, typed structs in `models/`, and factories in `database/factories/`.
3. Verify schema & write parity with `go-anything probe-db` (with `reset_argv`, `workload_argv`, and `normalize.masks: ["uuid", "rfc3339"]`) so baseline and Laravel Go leave identical rows in the database.
4. Use `laraveltest.RefreshDatabase` + `AssertDatabaseHas`/`AssertDatabaseCount`/`AssertModelExists` in `tests/feature/` for permanent CI safety.
