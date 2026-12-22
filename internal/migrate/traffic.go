package migrate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// TrafficRecordOptions configures the transparent loopback reverse proxy that
// records live/E2E requests against a running legacy app and saves ready-to-run
// probe-http v2 cases.
type TrafficRecordOptions struct {
	Upstream    string
	ListenAddr  string // default "127.0.0.1:0"
	OutFile     string // output JSON manifest path
	UnitID      string // default "recorded-http"
	MaxRequests int    // stop after N requests (0 = until context canceled)
	ReadyNotify io.Writer
}

// TrafficRecordResult summarizes recorded requests written to OutFile.
type TrafficRecordResult struct {
	ListenAddr string `json:"listen_addr"`
	Upstream   string `json:"upstream"`
	OutFile    string `json:"out_file"`
	Recorded   int    `json:"recorded"`
}

// RecordTraffic starts a loopback proxy in front of opts.Upstream, forwards
// every request transparently, and writes a probe-http sequence JSON file when
// MaxRequests is reached or ctx is canceled.
func RecordTraffic(ctx context.Context, opts TrafficRecordOptions) (TrafficRecordResult, error) {
	upstreamURL, err := url.Parse(strings.TrimSpace(opts.Upstream))
	if err != nil || (upstreamURL.Scheme != "http" && upstreamURL.Scheme != "https") || upstreamURL.Host == "" {
		return TrafficRecordResult{}, fmt.Errorf("invalid --upstream URL %q", opts.Upstream)
	}
	listen := cmp.Or(opts.ListenAddr, "127.0.0.1:0")
	ln, err := net.Listen("tcp4", listen)
	if err != nil {
		return TrafficRecordResult{}, fmt.Errorf("listen %s: %w", listen, err)
	}
	defer ln.Close()

	if opts.ReadyNotify != nil {
		_, _ = fmt.Fprintf(opts.ReadyNotify, "http://%s\n", ln.Addr().String())
	}

	var mu sync.Mutex
	var recorded []probeRequest
	var count atomic.Int64
	doneCtx, stop := context.WithCancel(ctx)
	defer stop()

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstreamURL)
			pr.Out.Host = upstreamURL.Host
		},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var bodyBytes []byte
		if r.Body != nil {
			bodyBytes, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}
		hdrs := make(map[string]string)
		for _, h := range []string{"Content-Type", "Accept", "Authorization", "X-Inertia", "X-Requested-With"} {
			if v := r.Header.Get(h); v != "" {
				hdrs[h] = v
			}
		}
		reqSpec := probeRequest{
			Method:          r.Method,
			Path:            r.URL.RequestURI(),
			Headers:         hdrs,
			ResponseHeaders: []string{"Content-Type", "Location"},
		}
		if len(bodyBytes) > 0 {
			reqSpec.Body = string(bodyBytes)
		}
		if len(reqSpec.Headers) == 0 {
			reqSpec.Headers = nil
		}

		proxy.ServeHTTP(w, r)

		mu.Lock()
		recorded = append(recorded, reqSpec)
		mu.Unlock()
		n := count.Add(1)
		if opts.MaxRequests > 0 && int(n) >= opts.MaxRequests {
			stop()
		}
	})

	srv := &http.Server{Handler: handler}
	go func() {
		<-doneCtx.Done()
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return TrafficRecordResult{}, err
	}

	mu.Lock()
	spec := httpProbe{Requests: recorded}
	mu.Unlock()

	outPath := cmp.Or(opts.OutFile, filepath.Join(".go-anything", "recorded-http.json"))
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return TrafficRecordResult{}, err
	}
	payload, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return TrafficRecordResult{}, err
	}
	if err := os.WriteFile(outPath, append(payload, '\n'), 0o600); err != nil {
		return TrafficRecordResult{}, err
	}

	return TrafficRecordResult{
		ListenAddr: "http://" + ln.Addr().String(),
		Upstream:   upstreamURL.String(),
		OutFile:    outPath,
		Recorded:   len(spec.Requests),
	}, nil
}
