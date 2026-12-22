// Package goanything is the official Laravel for Go companion package for
// incremental Strangler Fig migrations driven by go-anything.
//
// Install it in bootstrap/app.go during migration to proxy unmigrated routes
// (all HTTP methods) to your legacy upstream, protect ported units behind
// go.laravel.com/feature kill switches, mirror safe traffic in shadow mode,
// and record fallback journals. Once go-anything app gate and obligations pass
// with a 0% fallback rate, go-anything app lift removes this package cleanly.
package goanything

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/feature"
)

// Unit associates a migration unit ID with the URL prefixes it owns so it can
// be rolled out or rolled back independently via go.laravel.com/feature flags
// or the GO_ANYTHING_UNIT_<ID>=legacy kill switch.
type Unit struct {
	ID               string
	Prefixes         []string
	EnabledByDefault bool
}

// Config controls the Strangler Fig proxy, kill switches, shadow mirroring,
// and fallback journal written by the package.
type Config struct {
	// LegacyURL is the upstream URL of the legacy application (for example
	// "http://127.0.0.1:3000"). Overrides GO_ANYTHING_LEGACY_URL when set.
	LegacyURL string

	// Units declares migrated units guarded by Laravel feature flags and
	// environment kill switches.
	Units []Unit

	// JournalPath is the JSONL file where legacy fallbacks are recorded.
	// Defaults to ".go-anything/fallback-journal.jsonl".
	JournalPath string

	// ShadowEnabled mirrors eligible migrated requests to LegacyURL and logs
	// parity differences without affecting the client response. Can also be
	// enabled via GO_ANYTHING_SHADOW=true.
	ShadowEnabled bool

	// ShadowPath is the JSONL file where shadow mismatches are recorded.
	// Defaults to ".go-anything/shadow/mismatches.jsonl".
	ShadowPath string

	// ShadowMethods limits which HTTP methods are mirrored in shadow mode.
	// Defaults to GET, HEAD, and OPTIONS.
	ShadowMethods []string

	// ShadowSampleEvery mirrors 1 out of every N eligible requests (default 1).
	ShadowSampleEvery int

	// ShadowTimeout bounds each background shadow request (default 5s).
	ShadowTimeout time.Duration

	// ShadowIgnoreHeaders lists response header names excluded from shadow
	// parity comparison (defaults to Date, Set-Cookie, X-Request-Id, ETag).
	ShadowIgnoreHeaders []string

	// RouteHeader sets the diagnostic header name indicating whether Laravel Go
	// or the legacy upstream answered the request. Defaults to
	// "X-Go-Anything-Route"; set to "-" to disable.
	RouteHeader string

	// ExcludePrefixes lists paths that must never be proxied to legacy (for
	// example "/up" or "/vendor/").
	ExcludePrefixes []string
}

// Stats reports live Strangler Fig and shadow counters for the running app.
type Stats struct {
	GoHits            int64   `json:"go_hits"`
	LegacyHits        int64   `json:"legacy_hits"`
	KillSwitchHits    int64   `json:"kill_switch_hits"`
	FallbackRate      float64 `json:"fallback_rate"`
	ShadowComparisons int64   `json:"shadow_comparisons"`
	ShadowMismatches  int64   `json:"shadow_mismatches"`
}

// Package implements laravel.Package and exposes runtime Strangler Fig state.
type Package struct {
	configure []func(*Config)

	mu            sync.RWMutex
	cfg           Config
	legacyTarget  *url.URL
	proxy         *httputil.ReverseProxy
	unitFlags     map[string]*feature.Flag[feature.Global, bool]
	shadowClient  *http.Client
	shadowSem     chan struct{}
	journalMu     sync.Mutex
	shadowMu      sync.Mutex
	shadowCounter atomic.Int64
	goHits        atomic.Int64
	legacyHits    atomic.Int64
	killHits      atomic.Int64
	shadowCount   atomic.Int64
	shadowDiffs   atomic.Int64
	shadowWG      sync.WaitGroup
}

// New creates a go-anything Laravel package with optional code configuration.
func New(configure ...func(*Config)) *Package {
	return &Package{configure: configure}
}

// From retrieves the registered *Package service from any Laravel request,
// command, job, or test context.
func From(ctx context.Context) *Package {
	return laravel.ServicesOf[*Package](ctx)
}

// UnitFlagName returns the namespaced Laravel feature flag name for a unit.
func UnitFlagName(unitID string) string {
	return "go_anything.unit." + strings.ToLower(strings.TrimSpace(unitID))
}

// Register wires services, feature flags, Strangler Fig global middleware, and
// diagnostic console commands into the Laravel application.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		LegacyURL:           env.String("GO_ANYTHING_LEGACY_URL"),
		JournalPath:         env.String("GO_ANYTHING_FALLBACK_JOURNAL", filepath.Join(".go-anything", "fallback-journal.jsonl")),
		ShadowEnabled:       env.Bool("GO_ANYTHING_SHADOW", false),
		ShadowPath:          env.String("GO_ANYTHING_SHADOW_PATH", filepath.Join(".go-anything", "shadow", "mismatches.jsonl")),
		ShadowMethods:       []string{http.MethodGet, http.MethodHead, http.MethodOptions},
		ShadowSampleEvery:   env.Int("GO_ANYTHING_SHADOW_SAMPLE", 1),
		ShadowTimeout:       5 * time.Second,
		ShadowIgnoreHeaders: []string{"Date", "Set-Cookie", "X-Request-Id", "ETag", "Content-Length", "X-Go-Anything-Route"},
		RouteHeader:         "X-Go-Anything-Route",
		ExcludePrefixes:     []string{"/up"},
	}
	for _, fn := range p.configure {
		if fn != nil {
			fn(&cfg)
		}
	}
	if cfg.ShadowSampleEvery < 1 {
		cfg.ShadowSampleEvery = 1
	}
	if cfg.ShadowTimeout <= 0 {
		cfg.ShadowTimeout = 5 * time.Second
	}
	if len(cfg.ShadowMethods) == 0 {
		cfg.ShadowMethods = []string{http.MethodGet, http.MethodHead, http.MethodOptions}
	}

	var target *url.URL
	var proxy *httputil.ReverseProxy
	if strings.TrimSpace(cfg.LegacyURL) != "" {
		parsed, err := url.Parse(strings.TrimSpace(cfg.LegacyURL))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("goanything: invalid legacy URL %q (expected http:// or https:// host)", cfg.LegacyURL)
		}
		target = parsed
		proxy = newLegacyProxy(target)
	}

	flags := make(map[string]*feature.Flag[feature.Global, bool], len(cfg.Units))
	defs := make([]feature.Definition, 0, len(cfg.Units))
	for _, u := range cfg.Units {
		id := strings.TrimSpace(u.ID)
		if id == "" {
			return fmt.Errorf("goanything: unit ID cannot be empty")
		}
		if _, dup := flags[id]; dup {
			return fmt.Errorf("goanything: duplicate unit ID %q", id)
		}
		defaultOn := u.EnabledByDefault
		flag := feature.Define(UnitFlagName(id), func(_ context.Context, _ feature.Global) (bool, error) {
			return defaultOn, nil
		})
		flags[id] = flag
		defs = append(defs, flag)
	}

	p.mu.Lock()
	p.cfg = cfg
	p.legacyTarget = target
	p.proxy = proxy
	p.unitFlags = flags
	p.shadowClient = &http.Client{
		Timeout: cfg.ShadowTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	p.shadowSem = make(chan struct{}, 8)
	p.mu.Unlock()

	app.Services(p)
	if len(defs) > 0 {
		app.Features(defs...)
	}
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Append(StranglerMiddleware{pkg: p})
	})
	app.Commands(
		&StatusCommand{pkg: p},
		&FallbackCommand{pkg: p},
	)
	return nil
}

// UnitFlag returns the registered Laravel feature flag for unitID, if declared.
func (p *Package) UnitFlag(unitID string) (*feature.Flag[feature.Global, bool], bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	f, ok := p.unitFlags[unitID]
	return f, ok
}

// ConfigSnapshot returns a copy of the active package configuration.
func (p *Package) ConfigSnapshot() Config {
	p.mu.RLock()
	defer p.mu.RUnlock()
	c := p.cfg
	c.Units = slices.Clone(p.cfg.Units)
	c.ShadowMethods = slices.Clone(p.cfg.ShadowMethods)
	c.ShadowIgnoreHeaders = slices.Clone(p.cfg.ShadowIgnoreHeaders)
	c.ExcludePrefixes = slices.Clone(p.cfg.ExcludePrefixes)
	return c
}

// Stats returns live hit, fallback-rate, and shadow metrics.
func (p *Package) Stats() Stats {
	goH := p.goHits.Load()
	legH := p.legacyHits.Load()
	killH := p.killHits.Load()
	total := goH + legH
	var rate float64
	if total > 0 {
		rate = float64(legH) / float64(total)
	}
	return Stats{
		GoHits:            goH,
		LegacyHits:        legH,
		KillSwitchHits:    killH,
		FallbackRate:      rate,
		ShadowComparisons: p.shadowCount.Load(),
		ShadowMismatches:  p.shadowDiffs.Load(),
	}
}

// WaitShadow blocks until all in-flight background shadow comparisons finish.
// Useful in tests and graceful shutdown hooks.
func (p *Package) WaitShadow() {
	p.shadowWG.Wait()
}

func newLegacyProxy(target *url.URL) *httputil.ReverseProxy {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "go-anything legacy upstream error: "+err.Error(), http.StatusBadGateway)
		},
	}
	return proxy
}

func envKillSwitchLegacy(unitID string) bool {
	key := "GO_ANYTHING_UNIT_" + strings.ToUpper(strings.ReplaceAll(unitID, "-", "_"))
	val := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return val == "legacy" || val == "original" || val == "off" || val == "false" || val == "0"
}
