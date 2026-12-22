# Porting Ruby / Rails to Go + Laravel for Go

## 1:1 Mapping
- `config/routes.rb` (`resources :posts`) -> `route.Resource("posts", ...)` in `routes/web.go` / `routes/api.go`
- ActiveRecord models, migrations, seeds -> `models/`, `database/migrations/`, `database/seeders/`, `database/factories/`
- ActiveJob / Sidekiq -> `jobs/` (`jobs.All`) + `queue:work`
- ActionCable -> `routes/channels.go` + `broadcasting` + Reverb `websockets`
- Rake tasks -> `commands/` (`commands.All`)
- Devise / Pundit -> `go.laravel.com/auth` (`auth.Session[models.User]`, `auth.Ability` policies)
- ERB / ViewComponent / Hotwire -> `resources/views/` or Inertia v3 + React + Tailwind v4

## High-Frequency Semantic Traps
1. **Truthy `0` and `""`**: In Ruby only `nil` and `false` are falsy (unlike Python/JS).
2. **Implicit returns & `nil` safe navigation (`&.`)**: Guard nil pointers explicitly in Go to avoid nil-dereference panics.
3. **Symbol vs string hash keys**: Normalize keys cleanly into typed Go structs.
4. **ActiveSupport time zones & durations**: Always use `date.Now(ctx)` / explicit `time.Location` so `laraveltest.TravelTo` works deterministically.
