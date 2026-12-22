package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAnalyzeAndObligationsWorkflow(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "package.json", []byte(`{
		"dependencies": {
			"express": "^5.0.0",
			"react": "^19.0.0",
			"prisma": "^6.0.0",
			"bullmq": "^5.0.0",
			"ai": "^5.0.0"
		}
	}`), 0o600)
	writeFile(t, root, "server.js", []byte(`
		const express = require('express');
		const app = express();
		app.get('/api/notes', listNotes);
		app.post('/api/notes', createNote);
		const key = process.env.STRIPE_SECRET_KEY;
	`), 0o600)
	writeFile(t, root, "prisma/schema.prisma", []byte("model Note {\n  id Int @id\n}\n"), 0o600)
	writeFile(t, root, "pages/index.tsx", []byte("export default function Home() { return null; }\n"), 0o600)
	writeFile(t, root, ".env.example", []byte("DATABASE_URL=postgres://localhost/app\n"), 0o600)

	report, err := Analyze(t.Context(), root)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !slices.Contains(report.Frameworks, "Express") || !slices.Contains(report.Frameworks, "React") {
		t.Fatalf("missing detected frameworks: %v", report.Frameworks)
	}
	if report.RecommendedProfile.ID != "laravel-fullstack" {
		t.Fatalf("expected laravel-fullstack recommendation, got %s", report.RecommendedProfile.ID)
	}
	if len(report.Surface.Routes) != 2 || len(report.Surface.Tables) != 1 || len(report.Surface.Pages) != 1 || len(report.Surface.EnvVars) < 2 {
		t.Fatalf("unexpected surface discovery: %+v", report.Surface)
	}

	// Sync obligations and verify open blockers exist.
	ob, err := SyncObligations(t.Context(), root, "")
	if err != nil {
		t.Fatalf("SyncObligations: %v", err)
	}
	if ob.Ready || ob.OpenCount == 0 {
		t.Fatalf("expected open obligations, got %+v", ob)
	}

	// Wildcard waiver must be rejected.
	if _, err := WaiveObligation(t.Context(), root, "route:*", "skip all"); err == nil {
		t.Fatal("wildcard waiver should be rejected")
	}

	// Bind one and waive another, verifying ADR appended to DECISIONS.md.
	firstID := ob.Blockers[0].ID
	if _, err := BindObligation(t.Context(), root, firstID, "unit:notes-api", "covered"); err != nil {
		t.Fatalf("BindObligation: %v", err)
	}
	secondID := ob.Blockers[1].ID
	if _, err := WaiveObligation(t.Context(), root, secondID, "deprecated in v2"); err != nil {
		t.Fatalf("WaiveObligation: %v", err)
	}
	if _, err := AttestObligationFamily(t.Context(), root, "routes", "reviewed all Express routes"); err != nil {
		t.Fatalf("AttestObligationFamily: %v", err)
	}
	checked, err := CheckObligations(t.Context(), root)
	if err != nil {
		t.Fatalf("CheckObligations: %v", err)
	}
	if checked.VerifiedCount != 1 || checked.WaivedCount != 1 || len(checked.Attestations) != 1 {
		t.Fatalf("unexpected obligations check: %+v", checked)
	}
	decisions, err := os.ReadFile(filepath.Join(root, "migration", "DECISIONS.md"))
	if err != nil || !strings.Contains(string(decisions), "deprecated in v2") {
		t.Fatalf("expected waiver ADR in DECISIONS.md, got %s (%v)", decisions, err)
	}
}

func TestEffectsHTTPAndSMTPAndFilesystem(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	watchDir := filepath.Join(tmp, "out")
	if err := os.MkdirAll(watchDir, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OUT_FILE", filepath.Join(watchDir, "receipt.txt"))
	var out bytes.Buffer
	err = RunWithEffects(t.Context(), []string{self, "-test.run=^TestEffectsFixtureSubprocess$", "--", "go-anything-effects-fixture"}, EffectsOptions{
		EnableHTTP: true,
		EnableSMTP: true,
		WatchDir:   watchDir,
		EnvMap:     map[string]string{"WEBHOOK_URL": "http"},
		HTTPReply:  `{"received":true}`,
	}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunWithEffects: %v", err)
	}
	var res EffectsResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode EffectsResult: %v\n%s", err, out.String())
	}
	if res.ExitCode != 0 || len(res.HTTPCalls) != 1 || res.HTTPCalls[0].Path != "/hook" {
		t.Fatalf("unexpected HTTP effect capture: %+v", res)
	}
	if len(res.Emails) != 1 || res.Emails[0].From != "from@example.com" || !strings.Contains(res.Emails[0].Data, "Receipt ready") {
		t.Fatalf("unexpected SMTP effect capture: %+v", res.Emails)
	}
	if len(res.FileChanges) != 1 || res.FileChanges[0].Path != "receipt.txt" || res.FileChanges[0].Action != "created" {
		t.Fatalf("unexpected FS effect capture: %+v", res.FileChanges)
	}
}

func TestEffectsFixtureSubprocess(t *testing.T) {
	idx := slices.Index(os.Args, "--")
	if idx < 0 || len(os.Args) != idx+2 || os.Args[idx+1] != "go-anything-effects-fixture" {
		return
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(os.Getenv("WEBHOOK_URL")+"/hook", "application/json", strings.NewReader(`{"event":"paid"}`))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	fmt.Println(string(body))

	addr := os.Getenv("MAIL_HOST") + ":" + os.Getenv("MAIL_PORT")
	if err := smtp.SendMail(addr, nil, "from@example.com", []string{"to@example.com"}, []byte("Subject: Hello\r\n\r\nReceipt ready\r\n")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Getenv("OUT_FILE"), []byte("saved"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestProbeDBSQLiteAndRecordTraffic(t *testing.T) {
	pyBin := ""
	for _, candidate := range []string{"python3", "python"} {
		if p, err := exec.LookPath(candidate); err == nil && exec.CommandContext(t.Context(), p, "-c", "import sqlite3").Run() == nil {
			pyBin = p
			break
		}
	}
	if pyBin == "" {
		t.Skip("requires working python3/python with sqlite3")
	}
	tmp := t.TempDir()
	dbFile := filepath.Join(tmp, "app.sqlite")
	setupScript := filepath.Join(tmp, "seed.py")
	writeFile(t, tmp, "seed.py", []byte(`
import sqlite3, sys
conn = sqlite3.connect(sys.argv[1])
conn.execute("DROP TABLE IF EXISTS notes")
conn.execute("CREATE TABLE notes (id TEXT, body TEXT, created_at TEXT)")
conn.execute("INSERT INTO notes VALUES ('550e8400-e29b-41d4-a716-446655440000', 'hola', '2026-12-22T15:00:00Z')")
conn.commit()
`), 0o600)

	spec := fmt.Sprintf(`{
		"driver": "sqlite",
		"dsn": %q,
		"workload_argv": [%q, %q, %q],
		"normalize": {"masks": ["uuid", "rfc3339"]}
	}`, dbFile, pyBin, setupScript, dbFile)

	var out bytes.Buffer
	if err := ProbeDB(t.Context(), strings.NewReader(spec), &out); err != nil {
		t.Fatalf("ProbeDB: %v", err)
	}
	var dbRes ProbeDBResult
	if err := json.Unmarshal(out.Bytes(), &dbRes); err != nil {
		t.Fatalf("decode ProbeDBResult: %v\n%s", err, out.String())
	}
	if len(dbRes.Tables) != 1 || dbRes.Tables[0].Name != "notes" || dbRes.Tables[0].Count != 1 {
		t.Fatalf("unexpected DB snapshot: %+v", dbRes)
	}
	if !strings.Contains(dbRes.Tables[0].Rows[0], "<UUID>") || !strings.Contains(dbRes.Tables[0].Rows[0], "<TIMESTAMP>") {
		t.Fatalf("expected normalized row, got %s", dbRes.Tables[0].Rows[0])
	}

	// Test live traffic recorder proxy against a dummy upstream.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	outFile := filepath.Join(tmp, "recorded.json")
	readyCh := make(chan string, 1)
	notify := &firstLineNotify{ch: readyCh}
	resCh := make(chan TrafficRecordResult, 1)
	errCh := make(chan error, 1)
	go func() {
		r, err := RecordTraffic(t.Context(), TrafficRecordOptions{
			Upstream:    upstream.URL,
			OutFile:     outFile,
			MaxRequests: 2,
			ReadyNotify: notify,
		})
		if err != nil {
			errCh <- err
			return
		}
		resCh <- r
	}()

	proxyAddr := strings.TrimSpace(<-readyCh)
	resp1, err := http.Get(proxyAddr + "/api/ping")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp1.Body.Close()
	resp2, err := http.Post(proxyAddr+"/api/echo", "application/json", strings.NewReader(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()

	select {
	case err := <-errCh:
		t.Fatalf("RecordTraffic: %v", err)
	case rec := <-resCh:
		if rec.Recorded != 2 {
			t.Fatalf("expected 2 recorded requests, got %+v", rec)
		}
	}
	saved, err := os.ReadFile(outFile)
	if err != nil || !strings.Contains(string(saved), "/api/echo") {
		t.Fatalf("recorded traffic file missing expected path: %s (%v)", saved, err)
	}
}

func TestProbeBrowserHTMLAndSEOExtraction(t *testing.T) {
	if _, err := findHeadlessBrowser(); err != nil {
		t.Skip("headless chrome/chromium not available")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head>
			<title>Laravel Go Migration</title>
			<meta name="description" content="Verified frontend parity">
			<link rel="canonical" href="https://example.com/">
		</head><body><h1>Hola Mundo</h1><script>document.body.append(" JS-OK")</script></body></html>`)
	}))
	defer srv.Close()

	spec := fmt.Sprintf(`{"server":{"mode":"external","base_url":%q},"pages":[{"path":"/","check_text":"JS-OK"}]}`, srv.URL)
	var out, errBuf bytes.Buffer
	if err := ProbeBrowser(t.Context(), nil, ProbeHTTPOptions{}, strings.NewReader(spec), &out, &errBuf); err != nil {
		t.Fatalf("ProbeBrowser: %v\nstderr: %s", err, errBuf.String())
	}
	var pages []BrowserPageObs
	if err := json.Unmarshal(out.Bytes(), &pages); err != nil {
		t.Fatalf("decode BrowserPageObs: %v\n%s", err, out.String())
	}
	if len(pages) != 1 || pages[0].Title != "Laravel Go Migration" || pages[0].Meta["description"] != "Verified frontend parity" ||
		pages[0].ContainsCheck == nil || !*pages[0].ContainsCheck {
		t.Fatalf("unexpected browser observation: %+v", pages)
	}
}

type firstLineNotify struct {
	ch   chan string
	sent bool
}

func (f *firstLineNotify) Write(p []byte) (int, error) {
	if !f.sent {
		f.sent = true
		f.ch <- string(p)
	}
	return len(p), nil
}
