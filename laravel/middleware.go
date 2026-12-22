package goanything

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.laravel.com/feature"
	"go.laravel.com/web"
)

// StranglerMiddleware intercepts unmigrated routes (all HTTP methods),
// enforces per-unit kill switches, records fallback journals, and optionally
// mirrors eligible migrated traffic in shadow mode.
type StranglerMiddleware struct {
	pkg *Package
}

// FallbackEntry is appended to the JSONL fallback journal whenever a request
// is answered by the legacy upstream instead of Laravel for Go.
type FallbackEntry struct {
	Timestamp string `json:"timestamp"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	Unit      string `json:"unit,omitempty"`
	Reason    string `json:"reason"` // unmatched_route | kill_switch_env | kill_switch_feature
}

// ShadowMismatch is appended to the JSONL shadow mismatch log whenever a
// migrated Laravel Go handler diverges from the legacy upstream.
type ShadowMismatch struct {
	Timestamp       string   `json:"timestamp"`
	Method          string   `json:"method"`
	Path            string   `json:"path"`
	Route           string   `json:"route,omitempty"`
	GoStatus        int      `json:"go_status"`
	LegacyStatus    int      `json:"legacy_status"`
	DifferingFields []string `json:"differing_fields"`
	GoBodySHA256    string   `json:"go_body_sha256"`
	LegacyBodySHA   string   `json:"legacy_body_sha256"`
	GoBytes         int      `json:"go_bytes"`
	LegacyBytes     int      `json:"legacy_bytes"`
}

// Handle implements web.Middleware.
func (m StranglerMiddleware) Handle(r *web.Request, next web.Next) *web.Response {
	p := m.pkg
	p.mu.RLock()
	cfg := p.cfg
	proxy := p.proxy
	target := p.legacyTarget
	p.mu.RUnlock()

	if p.isExcluded(r.URL.Path, cfg.ExcludePrefixes) {
		return next(r)
	}

	// 1. Check per-unit kill switches BEFORE running the Laravel Go handler.
	if proxy != nil {
		if unit, ok := matchUnitPrefix(r.URL.Path, cfg.Units); ok {
			if envKillSwitchLegacy(unit.ID) {
				return p.proxyToLegacy(r, proxy, cfg, unit.ID, "kill_switch_env")
			}
			if flag, exists := p.UnitFlag(unit.ID); exists {
				active, err := feature.Active(r, flag)
				if err == nil && !active {
					return p.proxyToLegacy(r, proxy, cfg, unit.ID, "kill_switch_feature")
				}
			}
		}
	}

	// 2. Run normal Laravel routing + handlers.
	res := next(r)

	// 3. If no native Laravel route matched, proxy ANY HTTP method (GET, POST,
	// PUT, PATCH, DELETE, etc.) to the legacy upstream.
	if proxy != nil && r.Route().URI == "" && (res.Status == http.StatusNotFound || res.Status == http.StatusMethodNotAllowed) {
		return p.proxyToLegacy(r, proxy, cfg, "", "unmatched_route")
	}

	// 4. Native Laravel Go route answered the request.
	p.goHits.Add(1)
	if cfg.RouteHeader != "" && cfg.RouteHeader != "-" {
		res.WithHeader(cfg.RouteHeader, "laravel-go")
	}

	// 5. Optional asynchronous shadow mirroring for safe/configured methods.
	if cfg.ShadowEnabled && target != nil && p.shouldShadow(r.Method, cfg) {
		p.launchShadow(r, res, target, cfg)
	}

	return res
}

func (p *Package) proxyToLegacy(r *web.Request, proxy http.Handler, cfg Config, unitID, reason string) *web.Response {
	p.legacyHits.Add(1)
	if strings.HasPrefix(reason, "kill_switch") {
		p.killHits.Add(1)
	}
	p.recordFallback(cfg.JournalPath, FallbackEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Method:    r.Method,
		Path:      r.URL.Path,
		Unit:      unitID,
		Reason:    reason,
	})
	res := web.WrapHandler(proxy)(r)
	if cfg.RouteHeader != "" && cfg.RouteHeader != "-" {
		res.WithHeader(cfg.RouteHeader, "legacy-fallback")
	}
	return res
}

func (p *Package) isExcluded(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if prefix != "" && (path == prefix || strings.HasPrefix(path, prefix+"/")) {
			return true
		}
	}
	return false
}

func matchUnitPrefix(path string, units []Unit) (Unit, bool) {
	var matched Unit
	bestLen := -1
	for _, u := range units {
		for _, prefix := range u.Prefixes {
			norm := strings.TrimRight(prefix, "/")
			if norm == "" {
				norm = "/"
			}
			if path == norm || (norm == "/" && strings.HasPrefix(path, "/")) || strings.HasPrefix(path, norm+"/") {
				if len(norm) > bestLen {
					bestLen = len(norm)
					matched = u
				}
			}
		}
	}
	return matched, bestLen >= 0
}

func (p *Package) shouldShadow(method string, cfg Config) bool {
	if !slices.Contains(cfg.ShadowMethods, method) {
		return false
	}
	n := p.shadowCounter.Add(1)
	return n%int64(cfg.ShadowSampleEvery) == 0
}

func (p *Package) launchShadow(r *web.Request, res *web.Response, target *url.URL, cfg Config) {
	select {
	case p.shadowSem <- struct{}{}:
	default:
		// Drop shadow sample under heavy load so production latency is never impacted.
		return
	}
	method := r.Method
	reqURI := r.URL.RequestURI()
	routeURI := r.Route().URI
	reqHeaders := r.Header.Clone()
	goStatus := res.Status
	if goStatus == 0 {
		goStatus = http.StatusOK
	}
	goHeaders := res.Header.Clone()
	goBody := bytes.Clone(res.Body)

	p.shadowWG.Add(1)
	go func() {
		defer p.shadowWG.Done()
		defer func() { <-p.shadowSem }()

		ctx, cancel := context.WithTimeout(context.Background(), cfg.ShadowTimeout)
		defer cancel()

		upstreamURL := strings.TrimRight(target.String(), "/") + reqURI
		req, err := http.NewRequestWithContext(ctx, method, upstreamURL, nil)
		if err != nil {
			return
		}
		for k, vals := range reqHeaders {
			if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") {
				continue
			}
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("X-Go-Anything-Shadow", "1")

		resp, err := p.shadowClient.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		legacyBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return
		}
		p.shadowCount.Add(1)

		var diffs []string
		if goStatus != resp.StatusCode {
			diffs = append(diffs, "status")
		}
		if contentTypeChanged(goHeaders, resp.Header, cfg.ShadowIgnoreHeaders) {
			diffs = append(diffs, "content-type")
		}
		if !bytes.Equal(goBody, legacyBody) {
			diffs = append(diffs, "body")
		}
		if len(diffs) == 0 {
			return
		}
		p.shadowDiffs.Add(1)
		p.recordShadowMismatch(cfg.ShadowPath, ShadowMismatch{
			Timestamp:       time.Now().UTC().Format(time.RFC3339Nano),
			Method:          method,
			Path:            reqURI,
			Route:           routeURI,
			GoStatus:        goStatus,
			LegacyStatus:    resp.StatusCode,
			DifferingFields: diffs,
			GoBodySHA256:    sha256Hex(goBody),
			LegacyBodySHA:   sha256Hex(legacyBody),
			GoBytes:         len(goBody),
			LegacyBytes:     len(legacyBody),
		})
	}()
}

func contentTypeChanged(a, b http.Header, ignored []string) bool {
	for _, h := range ignored {
		if strings.EqualFold(h, "Content-Type") {
			return false
		}
	}
	ctA := strings.TrimSpace(strings.Split(a.Get("Content-Type"), ";")[0])
	ctB := strings.TrimSpace(strings.Split(b.Get("Content-Type"), ";")[0])
	if ctA == "" && ctB == "" {
		return false
	}
	return !strings.EqualFold(ctA, ctB)
}

func (p *Package) recordFallback(path string, entry FallbackEntry) {
	if path == "" {
		return
	}
	p.journalMu.Lock()
	defer p.journalMu.Unlock()
	appendJSONLine(path, entry)
}

func (p *Package) recordShadowMismatch(path string, entry ShadowMismatch) {
	if path == "" {
		return
	}
	p.shadowMu.Lock()
	defer p.shadowMu.Unlock()
	appendJSONLine(path, entry)
}

func appendJSONLine(path string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(data, '\n'))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
