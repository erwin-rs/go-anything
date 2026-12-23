package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestManifestV2NormalizersEnvSetupAndRichDiff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	root := t.TempDir()
	// Script emits dynamic UUID + timestamp + different JSON key order across runs,
	// plus uses an env var and resets a state file via setup hook.
	writeFile(t, root, "reset.sh", []byte("#!/bin/sh\nrm -f state.txt\n"), 0o700)
	writeFile(t, root, "base.sh", []byte(`#!/bin/sh
echo "run" >> state.txt
count=$(wc -l < state.txt | tr -d ' ')
ts=$(date -u +%Y-%m-%dT%H:%M:%SZ)
printf '{"id":"550e8400-e29b-41d4-a716-44665544000%s","created_at":"%s","env":"%s","score":1.0000001,"items":[]}\n' "$count" "$ts" "${APP_MODE:-none}"
`), 0o700)
	writeFile(t, root, "cand.sh", []byte(`#!/bin/sh
echo "run" >> state.txt
ts="2026-12-22T18:00:00Z"
printf '{"items":[],"score":1.0000002,"env":"%s","created_at":"%s","id":"11111111-2222-3333-4444-555555555555"}\n' "${APP_MODE:-none}" "$ts"
`), 0o700)
	writeFile(t, root, "bad.sh", []byte(`#!/bin/sh
printf '{"items":null,"score":2.5,"env":"wrong","created_at":"2026-12-22T18:00:00Z","id":"11111111-2222-3333-4444-555555555555"}\n'
`), 0o700)

	m := manifest{
		Version: 2,
		Unit:    "dynamic-api",
		Normalize: NormalizeSpec{
			Masks:          []string{"uuid", "rfc3339"},
			JSONSemantic:   true,
			FloatTolerance: 1e-5,
		},
		Cases: []scenario{{
			ID: "create-item",
			Baseline: commandSpec{
				Argv:  []string{"./base.sh"},
				Env:   map[string]string{"APP_MODE": "testing"},
				Setup: &commandSpec{Argv: []string{"./reset.sh"}},
			},
			Candidate: commandSpec{
				Argv:  []string{"./cand.sh"},
				Env:   map[string]string{"APP_MODE": "testing"},
				Setup: &commandSpec{Argv: []string{"./reset.sh"}},
			},
		}},
	}
	writeJSON(t, root, fixtureManifest, m)

	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err != nil {
		t.Fatalf("Capture baseline: %v", err)
	}
	if _, err := Capture(t.Context(), root, fixtureManifest, "candidate"); err != nil {
		t.Fatalf("Capture candidate: %v", err)
	}
	comp, err := Compare(t.Context(), root, fixtureManifest)
	if err != nil || !comp.Ready {
		t.Fatalf("expected normalized match, got %+v (%v)", comp, err)
	}
	if len(comp.Normalizers) < 3 {
		t.Fatalf("expected normalizers transparently reported, got %v", comp.Normalizers)
	}

	// Write contract lock and verify check passes.
	lockReport, err := WriteContract(t.Context(), root, fixtureManifest)
	if err != nil || !lockReport.Locked || !lockReport.Valid {
		t.Fatalf("WriteContract: %+v (%v)", lockReport, err)
	}
	if _, err := CheckContract(t.Context(), root, fixtureManifest, lockReport.ContractSHA256); err != nil {
		t.Fatalf("CheckContract: %v", err)
	}

	// Swap candidate to bad.sh -> verify rich JSONPath diff + root cause grouping + redaction.
	m.Cases[0].Candidate.Argv = []string{"./bad.sh"}
	writeJSON(t, root, fixtureManifest, m)
	// Re-lock not done: Compare must detect contract lock violation if baseline was recaptured with dropped normalizer/case.
	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err != nil {
		t.Fatal(err)
	}
	if _, err := Capture(t.Context(), root, fixtureManifest, "candidate"); err != nil {
		t.Fatal(err)
	}
	if _, err := Compare(t.Context(), root, fixtureManifest); err == nil || !strings.Contains(err.Error(), "contract lock violated") {
		t.Fatalf("expected contract lock violation after manifest change, got %v", err)
	}

	// Explicitly re-lock and inspect structured diff.
	if _, err := WriteContract(t.Context(), root, fixtureManifest); err != nil {
		t.Fatal(err)
	}
	diffComp, err := CompareWithOptions(t.Context(), root, fixtureManifest, CompareOptions{IncludeDiffs: true})
	if err != nil || diffComp.Ready {
		t.Fatalf("expected mismatch, got %+v (%v)", diffComp, err)
	}
	if len(diffComp.Cases) != 1 || len(diffComp.Cases[0].Diffs) != 1 || diffComp.Cases[0].Diffs[0].Kind != "json" {
		t.Fatalf("expected rich JSON diff, got %+v", diffComp.Cases)
	}
	if len(diffComp.Cases[0].Diffs[0].JSONDiffs) < 2 || len(diffComp.Groups) != 1 {
		t.Fatalf("expected JSONDiffs and MismatchGroup, got %+v", diffComp)
	}

	// Redacted diff must hide raw values.
	redacted, err := CompareWithOptions(t.Context(), root, fixtureManifest, CompareOptions{IncludeDiffs: true, Redact: true})
	if err != nil {
		t.Fatal(err)
	}
	rawJSON, _ := json.Marshal(redacted)
	if strings.Contains(string(rawJSON), `"wrong"`) {
		t.Fatalf("redacted diff leaked raw candidate value: %s", rawJSON)
	}
}

func TestProbeHTTPV2BindingsExternalMultipartAndLargeHash(t *testing.T) {
	items := make(map[string]string)
	nextID := 100
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/up":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok")
		case r.Method == http.MethodGet && r.URL.Path == "/csrf":
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "tok-99", Path: "/"})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<input type="hidden" name="_token" value="form-tok-77">`)
		case r.Method == http.MethodPost && r.URL.Path == "/items":
			if r.Header.Get("X-XSRF-TOKEN") != "tok-99" {
				http.Error(w, "bad csrf", http.StatusForbidden)
				return
			}
			body, _ := io.ReadAll(r.Body)
			nextID++
			id := fmt.Sprintf("%d", nextID)
			items[id] = string(body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"data":{"id":%s,"token":"%s"}}`, id, r.Header.Get("X-Form-Token"))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/items/"):
			id := strings.TrimPrefix(r.URL.Path, "/items/")
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, items[id])
		case r.Method == http.MethodPost && r.URL.Path == "/upload":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f, h, err := r.FormFile("doc")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			_, _ = fmt.Fprintf(w, "%s:%s:%s", h.Filename, r.FormValue("note"), string(b))
		case r.Method == http.MethodGet && r.URL.Path == "/bundle.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write(bytes.Repeat([]byte("x"), 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	spec := fmt.Sprintf(`{
		"server": {
			"mode": "external",
			"base_url": %q,
			"ready_path": "/up",
			"hash_large_bodies_over": 1024
		},
		"requests": [
			{
				"name": "csrf",
				"method": "GET",
				"path": "/csrf",
				"extract": {
					"xsrf": "cookie:XSRF-TOKEN",
					"form_tok": "regex:value=\"([^\"]+)\""
				}
			},
			{
				"name": "create",
				"method": "POST",
				"path": "/items",
				"headers": {
					"Content-Type": "text/plain",
					"X-XSRF-TOKEN": "{{xsrf}}",
					"X-Form-Token": "{{form_tok}}"
				},
				"body": "hello-item",
				"extract": {
					"item_id": "json:$.data.id"
				}
			},
			{
				"method": "GET",
				"path": "/items/{{item_id}}"
			},
			{
				"method": "POST",
				"path": "/upload",
				"multipart": [
					{"field": "note", "content": "id={{item_id}}"},
					{"field": "doc", "filename": "a.txt", "content_type": "text/plain", "content": "file-data"}
				]
			},
			{
				"method": "GET",
				"path": "/bundle.js"
			}
		]
	}`, srv.URL)

	var stdout, stderr bytes.Buffer
	if err := ProbeHTTP(t.Context(), nil, strings.NewReader(spec), &stdout, &stderr); err != nil {
		t.Fatalf("ProbeHTTP v2 failed: %v\nstderr: %s", err, stderr.String())
	}
	var res []probeResponse
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, stdout.String())
	}
	if len(res) != 5 {
		t.Fatalf("got %d responses, want 5", len(res))
	}
	if res[1].Status != http.StatusCreated || string(res[2].Body) != "hello-item" {
		t.Fatalf("response binding failed: %+v", res[1:3])
	}
	if string(res[3].Body) != "a.txt:id=101:file-data" {
		t.Fatalf("multipart upload failed: %q", res[3].Body)
	}
	if res[4].BodySHA256 == "" || res[4].BodyBytes != 4096 || len(res[4].Body) != 0 {
		t.Fatalf("expected large body digest mode, got %+v", res[4])
	}
}

func TestProbeHTTPV2PortEnvAndReadyPolling(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	spec := `{"requests":[{"method":"GET","path":"/api","response_headers":["Content-Type"]}]}`
	var stdout, stderr bytes.Buffer
	err = ProbeHTTPWithOptions(
		t.Context(),
		[]string{self, "-test.run=^TestProbeHTTPFixtureSubprocess$", "--", "go-anything-probe-http-fixture"},
		ProbeHTTPOptions{ReadyPath: "/up", ReadyTimeoutMS: 10000},
		strings.NewReader(spec),
		&stdout,
		&stderr,
	)
	if err != nil {
		t.Fatalf("port_env + ready probe failed: %v\nstderr: %s", err, stderr.String())
	}
	var res []probeResponse
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Status != 200 || string(res[0].Body) != `{"hello":"laravel-go"}` {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestProbeHTTPFixtureSubprocess(t *testing.T) {
	idx := slices.Index(os.Args, "--")
	if idx < 0 || len(os.Args) != idx+2 || os.Args[idx+1] != "go-anything-probe-http-fixture" {
		return
	}
	// Emulate a standard server (like Laravel Go ./app or FastAPI) that reads SERVER_PORT/PORT,
	// prints noisy startup logs to stdout, and serves /up.
	fmt.Println("Starting noisy banner on stdout...")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /up", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("up"))
	})
	mux.HandleFunc("GET /api", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"hello":"laravel-go"}`))
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:"+os.Getenv("SERVER_PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := http.Serve(ln, mux); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
