package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProbeHTTPHeadersCookiesAndRedirects(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	serverArgs := []string{self, "-test.run=^TestHTTPProbeFixtureServer$", "--", "go-anything-http-server"}

	spec := `{
		"requests": [
			{
				"method": "POST",
				"path": "/echo",
				"headers": {
					"Content-Type": "application/json",
					"Authorization": "Bearer secret-token",
					"X-Inertia": "true",
					"X-Custom-Header": "hola"
				},
				"body": "{\"ok\":true}",
				"response_headers": ["Content-Type", "X-Seen-Auth", "X-Seen-Inertia", "X-Seen-Custom"]
			},
			{
				"method": "GET",
				"path": "/login",
				"response_headers": ["Location"]
			},
			{
				"method": "GET",
				"path": "/whoami",
				"response_headers": ["Content-Type"]
			}
		]
	}`

	var stdout, stderr bytes.Buffer
	if err := ProbeHTTP(t.Context(), serverArgs, strings.NewReader(spec), &stdout, &stderr); err != nil {
		t.Fatalf("ProbeHTTP failed: %v\nstderr: %s", err, stderr.String())
	}

	var responses []probeResponse
	if err := json.Unmarshal(stdout.Bytes(), &responses); err != nil {
		t.Fatalf("decode responses: %v\n%s", err, stdout.String())
	}
	if len(responses) != 3 {
		t.Fatalf("got %d responses, want 3", len(responses))
	}
	if responses[0].Status != http.StatusCreated {
		t.Fatalf("req 1 status = %d, want 201", responses[0].Status)
	}
	if got := responses[0].Headers["X-Seen-Auth"]; !slices.Equal(got, []string{"Bearer secret-token"}) {
		t.Fatalf("X-Seen-Auth = %v", got)
	}
	if got := responses[0].Headers["X-Seen-Inertia"]; !slices.Equal(got, []string{"true"}) {
		t.Fatalf("X-Seen-Inertia = %v", got)
	}
	if got := responses[0].Headers["X-Seen-Custom"]; !slices.Equal(got, []string{"hola"}) {
		t.Fatalf("X-Seen-Custom = %v", got)
	}
	if string(responses[0].Body) != `{"ok":true}` {
		t.Fatalf("req 1 body = %q", responses[0].Body)
	}
	// Redirect must not be followed automatically, and session cookie must persist to req 3.
	if responses[1].Status != http.StatusFound || !slices.Equal(responses[1].Headers["Location"], []string{"/whoami"}) {
		t.Fatalf("req 2 redirect = %+v", responses[1])
	}
	if responses[2].Status != http.StatusOK || string(responses[2].Body) != "cookie=session-42" {
		t.Fatalf("req 3 cookie jar failed: status=%d body=%q", responses[2].Status, responses[2].Body)
	}
}

func TestProbeHTTPRejectsBadHeadersAndPaths(t *testing.T) {
	cases := []struct {
		name string
		spec string
		want string
	}{
		{
			name: "duplicate-case-insensitive-header",
			spec: `{"requests":[{"path":"/","headers":{"Content-Type":"text/plain","content-type":"application/json"}}]}`,
			want: "duplicate HTTP header",
		},
		{
			name: "invalid-header-name",
			spec: `{"requests":[{"path":"/","headers":{"Bad Header":"x"}}]}`,
			want: "invalid HTTP header name",
		},
		{
			name: "crlf-header-value",
			spec: `{"requests":[{"path":"/","headers":{"X-Test":"a\r\nb"}}]}`,
			want: "invalid HTTP header value",
		},
		{
			name: "unknown-top-level-key-still-rejected",
			spec: `{"Requests":[{"path":"/"}]}`,
			want: "invalid JSON field",
		},
		{
			name: "protocol-relative-path",
			spec: `{"requests":[{"path":"//evil.example/"}]}`,
			want: "must be a path on the loopback server",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := ProbeHTTP(t.Context(), []string{"/bin/true"}, strings.NewReader(tc.spec), &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got error %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLegacyEvidenceDirBackwardCompatibility(t *testing.T) {
	root, command := fixture(t)
	m := fixtureSpec(command("quiet"), command("quiet"))
	writeJSON(t, root, fixtureManifest, m)
	capture(t, root, "baseline")
	capture(t, root, "candidate")

	// Move evidence from .go-anything to legacy .anything-go and verify Compare still succeeds.
	if err := os.Rename(filepath.Join(root, evidenceDir), filepath.Join(root, legacyEvidenceDir)); err != nil {
		t.Fatal(err)
	}
	comp, err := Compare(t.Context(), root, fixtureManifest)
	if err != nil || !comp.Ready {
		t.Fatalf("expected legacy .anything-go evidence to remain readable, got %+v (%v)", comp, err)
	}
}

func TestHTTPProbeFixtureServer(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) != index+2 || os.Args[index+1] != "go-anything-http-server" {
		return
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(listener.Addr().(*net.TCPAddr).Port)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
		w.Header().Set("X-Seen-Auth", r.Header.Get("Authorization"))
		w.Header().Set("X-Seen-Inertia", r.Header.Get("X-Inertia"))
		w.Header().Set("X-Seen-Custom", r.Header.Get("X-Custom-Header"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	})
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "session-42", Path: "/"})
		w.Header().Set("Location", "/whoami")
		w.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("sid")
		val := "none"
		if err == nil {
			val = cookie.Value
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprintf(w, "cookie=%s", val)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(listener)
	os.Exit(0)
}
