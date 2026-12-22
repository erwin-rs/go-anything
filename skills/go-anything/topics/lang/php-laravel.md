# Porting PHP / Laravel PHP to Laravel for Go

Laravel PHP -> Laravel for Go is the cleanest 1:1 migration path in the industry, but watch PHP's runtime quirks:

## 1:1 Mapping
- `routes/web.php`, `routes/api.php`, `routes/channels.php` -> `routes/web.go`, `routes/api.go`, `routes/channels.go`
- Controllers -> `handlers/<resource>/` (`Index`, `Create`, `Store`, `Show`, `Edit`, `Update`, `Destroy`)
- FormRequest -> typed struct with `Rules() validation.Rules` + `r.Validate[T]()`
- Eloquent Models & Migrations -> `models/` + `database/migrations/` + `database/factories/` + `database/seeders/`
- Artisan -> `commands/` (`go.laravel.com/console`)
- Horizon / Queues -> `jobs/` (`go.laravel.com/queue`) & durable `workflows/`
- Pennant -> `features/` (`go.laravel.com/feature`)
- Reverb -> `go.laravel.com/broadcasting` + `websockets`
- Blade / Inertia -> `resources/views/` (`html/template`) or Inertia v3 + React + Vite Plus

## High-Frequency Semantic Traps
1. **PHP associative arrays vs empty arrays**: PHP `[]` serializes as `[]` even when typed as a map; in Go a `map[string]any{}` serializes as `{}` and a `[]any{}` serializes as `[]`. Match the exact wire type!
2. **Loose equality (`==`) & string-to-number coercion**: PHP `"01" == 1` is true; Go never coerces types implicitly.
3. **Slash escaping in PHP `json_encode`**: PHP escapes `/` as `\/` by default unless `JSON_UNESCAPED_SLASHES` is set.
4. **Request lifecycle**: PHP resets memory every request; Laravel for Go is a long-lived concurrent process — **services in `services/services.go` are shared across goroutines and MUST be concurrency-safe!** Never store per-request user/state on a service struct.
