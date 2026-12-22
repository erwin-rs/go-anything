package goanything_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/feature"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	goanything "github.com/erwin-rs/go-anything/laravel"
)

func newLegacyUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/legacy-page":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "from-legacy-get")
		case r.Method == http.MethodPost && r.URL.Path == "/api/legacy-write":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"legacy_echo":"`+string(body)+`"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/notes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"source":"legacy","items":["a"]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/parity":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestApp(t *testing.T, legacyURL string, tmp string, shadow bool, extra ...laraveltest.Option) (*laraveltest.Client, *goanything.Package) {
	t.Helper()
	pkg := goanything.New(func(cfg *goanything.Config) {
		cfg.LegacyURL = legacyURL
		cfg.JournalPath = filepath.Join(tmp, "fallback-journal.jsonl")
		cfg.ShadowEnabled = shadow
		cfg.ShadowPath = filepath.Join(tmp, "shadow-mismatches.jsonl")
		cfg.Units = []goanything.Unit{
			{ID: "notes-api", Prefixes: []string{"/api/notes"}, EnabledByDefault: true},
		}
	})
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Health: "/up",
			API: func(route *routing.Router, _ *config.Config) {
				route.Get("/notes", func(r *web.Request) *web.Response {
					return web.JSON(map[string]any{"source": "laravel-go", "items": []string{"a"}})
				}).Name("notes.index")
				route.Get("/parity", func(r *web.Request) *web.Response {
					return web.Text(`{"ok":true}`).WithHeader("Content-Type", "application/json")
				}).Name("parity.show")
			},
		},
	}, extra...)
	return client, pkg
}

func TestStranglerFigProxiesAllMethodsAndTracksFallbackRate(t *testing.T) {
	legacy := newLegacyUpstream(t)
	tmp := t.TempDir()
	client, pkg := newTestApp(t, legacy.URL, tmp, false)

	// Unmigrated GET falls back to legacy.
	client.Get("/legacy-page").
		AssertOK().
		AssertSee("from-legacy-get").
		AssertHeader("X-Go-Anything-Route", "legacy-fallback")

	// Unmigrated POST also falls back to legacy (unlike route.Fallback which only handles GET/HEAD).
	client.PostJSON("/api/legacy-write", map[string]string{"msg": "hola"}).
		AssertCreated().
		AssertSee("hola").
		AssertHeader("X-Go-Anything-Route", "legacy-fallback")

	// Migrated route is served natively by Laravel for Go.
	client.GetJSON("/api/notes").
		AssertOK().
		AssertJSONPath("source", "laravel-go").
		AssertHeader("X-Go-Anything-Route", "laravel-go")

	// Health route is excluded and served natively.
	client.Get("/up").AssertOK()

	stats := pkg.Stats()
	if stats.GoHits != 1 || stats.LegacyHits != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Verify fallback journal recorded both unmatched routes.
	journal, err := os.ReadFile(filepath.Join(tmp, "fallback-journal.jsonl"))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	if !strings.Contains(string(journal), "/legacy-page") || !strings.Contains(string(journal), "/api/legacy-write") {
		t.Fatalf("journal missing fallback entries: %s", journal)
	}

	// Console commands must run cleanly in Laravel test client.
	client.Command("go-anything:status --json").
		AssertSuccessful().
		AssertOutputContains(`"legacy_hits": 2`)
	client.Command("go-anything:fallbacks --json").
		AssertSuccessful().
		AssertOutputContains(`/api/legacy-write`)
}

func TestKillSwitchFeatureFlagAndEnvFallback(t *testing.T) {
	legacy := newLegacyUpstream(t)
	tmp := t.TempDir()
	client, pkg := newTestApp(t, legacy.URL, tmp, false)

	// Feature flag kill switch turns /api/notes back to legacy without redeploy.
	flag, ok := pkg.UnitFlag("notes-api")
	if !ok {
		t.Fatal("missing notes-api feature flag")
	}
	feature.Fake(client.Context(), flag, false)
	client.Get("/api/notes").
		AssertOK().
		AssertSee(`"source":"legacy"`).
		AssertHeader("X-Go-Anything-Route", "legacy-fallback")

	// Re-enabling feature flag restores Laravel Go handler.
	feature.Fake(client.Context(), flag, true)
	client.GetJSON("/api/notes").
		AssertOK().
		AssertJSONPath("source", "laravel-go").
		AssertHeader("X-Go-Anything-Route", "laravel-go")

	// Environment kill switch overrides even when feature flag is active.
	t.Setenv("GO_ANYTHING_UNIT_NOTES_API", "legacy")
	client.Get("/api/notes").
		AssertOK().
		AssertSee(`"source":"legacy"`).
		AssertHeader("X-Go-Anything-Route", "legacy-fallback")

	if pkg.Stats().KillSwitchHits != 2 {
		t.Fatalf("expected 2 kill switch hits, got %+v", pkg.Stats())
	}
}

func TestShadowMirroringLogsDivergencesOnly(t *testing.T) {
	legacy := newLegacyUpstream(t)
	tmp := t.TempDir()
	client, pkg := newTestApp(t, legacy.URL, tmp, true)

	// Matching route -> shadow comparison runs, 0 mismatches.
	client.Get("/api/parity").AssertOK()
	// Divergent route (laravel-go vs legacy) -> shadow logs mismatch asynchronously.
	client.Get("/api/notes").AssertOK()
	pkg.WaitShadow()

	stats := pkg.Stats()
	if stats.ShadowComparisons != 2 || stats.ShadowMismatches != 1 {
		t.Fatalf("unexpected shadow stats: %+v", stats)
	}

	raw, err := os.ReadFile(filepath.Join(tmp, "shadow-mismatches.jsonl"))
	if err != nil {
		t.Fatalf("read shadow mismatches: %v", err)
	}
	var entry goanything.ShadowMismatch
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &entry); err != nil {
		t.Fatalf("decode shadow mismatch: %v\n%s", err, raw)
	}
	if entry.Path != "/api/notes" || entry.GoStatus != 200 || entry.LegacyStatus != 200 {
		t.Fatalf("unexpected shadow mismatch entry: %+v", entry)
	}
}

func TestStartupRejectsInvalidLegacyURL(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(),
		Env:    config.NewEnv(map[string]string{"GO_ANYTHING_LEGACY_URL": "not-a-valid-url"}),
		Packages: []laravel.Package{
			goanything.New(),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid legacy URL") {
		t.Fatalf("expected startup error for invalid legacy URL, got %v", err)
	}
}
