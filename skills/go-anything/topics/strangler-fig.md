# Strangler Fig Front Door with `github.com/erwin-rs/go-anything/laravel`

Instead of rewriting an entire app in the dark, mount the official `go-anything/laravel` package in your Laravel for Go app from day 1.

## Setup in `bootstrap/app.go`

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
				cfg.ShadowEnabled = false // or GO_ANYTHING_SHADOW=true
			}),
		},
		// ... Routes, Drivers, Middleware
	}
}
```

## How It Works
1. **All-Method Fallback Proxy**: Unlike `route.Fallback` (which in Laravel Go only handles `GET`/`HEAD`), `StranglerMiddleware` intercepts any unmatched request (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS`, `HEAD`) and reverse-proxies it cleanly to `LegacyURL`, logging `.go-anything/fallback-journal.jsonl`.
2. **Instant Kill Switches (Zero Redeploy)**:
   - Runtime feature flag: `go_anything.unit.<id>` via `go.laravel.com/feature` (supports per-user or percentage canary rollout with `lottery.Odds`).
   - Emergency env override: `GO_ANYTHING_UNIT_<UPPER_ID>=legacy`.
3. **Shadow Traffic Mirroring**: When `GO_ANYTHING_SHADOW=true`, safe methods (`GET`, `HEAD`, `OPTIONS`) served by Laravel Go are mirrored asynchronously to `LegacyURL` with bounded concurrency; divergences land in `.go-anything/shadow/mismatches.jsonl`.
4. **Live Diagnostics**: Run `laravel go-anything:status --json` and `laravel go-anything:fallbacks --json` inside the Laravel Go app.
5. **Clean Lift**: When fallback rate hits `0%`, `app gate` is green, and `obligations --check` reports 0 blockers, run `go-anything app lift --emit-tests --write-cutover` to remove `goanything.New(...)` and ship pure Laravel for Go.
