package migrate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// EffectsOptions configures local loopback side-effect capture sinks (outbound
// HTTP webhooks/APIs, SMTP emails, and filesystem mutations) around any command.
type EffectsOptions struct {
	EnableHTTP bool
	EnableSMTP bool
	WatchDir   string
	EnvMap     map[string]string // e.g. {"STRIPE_BASE_URL": "http", "MAIL_HOST": "smtp_host", "MAIL_PORT": "smtp_port"}
	HTTPReply  string            // canned JSON reply body for the mock HTTP sink
	HTTPStatus int               // canned status code (default 200)
	TimeoutMS  int
}

// RecordedHTTPCall captures an outbound HTTP call made by the system under test.
type RecordedHTTPCall struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    string              `json:"body"`
}

// RecordedEmail captures an outbound SMTP message sent by the system under test.
type RecordedEmail struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	Data string   `json:"data"`
}

// FileChange captures a filesystem side effect inside WatchDir.
type FileChange struct {
	Path   string `json:"path"`
	Action string `json:"action"` // created | modified | deleted
	SHA256 string `json:"sha256,omitempty"`
}

// EffectsResult is emitted deterministically on stdout so `go-anything capture`
// and `gate` can compare external side effects between baseline and Laravel Go.
type EffectsResult struct {
	ExitCode    int                `json:"exit_code"`
	Stdout      string             `json:"stdout"`
	Stderr      string             `json:"stderr"`
	HTTPCalls   []RecordedHTTPCall `json:"http_calls"`
	Emails      []RecordedEmail    `json:"emails"`
	FileChanges []FileChange       `json:"file_changes"`
}

// RunWithEffects runs args with local loopback HTTP/SMTP sinks and optional
// directory diffing, printing deterministic JSON observations to stdout.
func RunWithEffects(ctx context.Context, args []string, opts EffectsOptions, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected a command after --")
	}
	if opts.HTTPStatus == 0 {
		opts.HTTPStatus = http.StatusOK
	}
	timeout := 30 * time.Second
	if opts.TimeoutMS > 0 {
		timeout = time.Duration(opts.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	envOverrides := make(map[string]string)

	var httpMu sync.Mutex
	httpCalls := []RecordedHTTPCall{}
	if opts.EnableHTTP {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 256<<10))
			hdrs := map[string][]string{}
			for _, k := range []string{"Content-Type", "Authorization", "Accept"} {
				if vals := r.Header.Values(k); len(vals) > 0 {
					hdrs[k] = vals
				}
			}
			httpMu.Lock()
			httpCalls = append(httpCalls, RecordedHTTPCall{
				Method:  r.Method,
				Path:    r.URL.RequestURI(),
				Headers: hdrs,
				Body:    string(body),
			})
			httpMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(opts.HTTPStatus)
			if opts.HTTPReply != "" {
				_, _ = io.WriteString(w, opts.HTTPReply)
			} else {
				_, _ = io.WriteString(w, `{"ok":true}`)
			}
		}))
		defer srv.Close()
		envOverrides["GO_ANYTHING_EFFECT_HTTP_URL"] = srv.URL
		for k, kind := range opts.EnvMap {
			if kind == "http" {
				envOverrides[k] = srv.URL
			}
		}
	}

	var smtpMu sync.Mutex
	emails := []RecordedEmail{}
	if opts.EnableSMTP {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("start SMTP sink: %w", err)
		}
		defer ln.Close()
		addr := ln.Addr().String()
		host, port, _ := net.SplitHostPort(addr)
		envOverrides["GO_ANYTHING_EFFECT_SMTP_ADDR"] = addr
		envOverrides["MAIL_HOST"] = host
		envOverrides["MAIL_PORT"] = port
		for k, kind := range opts.EnvMap {
			switch kind {
			case "smtp":
				envOverrides[k] = addr
			case "smtp_host":
				envOverrides[k] = host
			case "smtp_port":
				envOverrides[k] = port
			}
		}
		go serveFakeSMTP(ctx, ln, &smtpMu, &emails)
	}

	var beforeFS map[string]string
	if opts.WatchDir != "" {
		var err error
		beforeFS, err = snapshotDirHashes(opts.WatchDir)
		if err != nil {
			return fmt.Errorf("snapshot watch dir: %w", err)
		}
	}

	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = mergedEnv(envOverrides)
	cmd.Stdin = stdin
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	cmd.WaitDelay = 250 * time.Millisecond
	configureProcessGroup(cmd)

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if exited, ok := errors.AsType[*exec.ExitError](runErr); ok && exited.ExitCode() >= 0 {
			exitCode = exited.ExitCode()
		} else {
			if msg := strings.TrimSpace(errBuf.String()); msg != "" {
				return fmt.Errorf("run command: %w: %s", runErr, truncateStr(msg, 240))
			}
			return fmt.Errorf("run command: %w", runErr)
		}
	}

	fileChanges := []FileChange{}
	if opts.WatchDir != "" {
		afterFS, err := snapshotDirHashes(opts.WatchDir)
		if err != nil {
			return fmt.Errorf("resnapshot watch dir: %w", err)
		}
		fileChanges = diffDirSnapshots(beforeFS, afterFS)
	}

	httpMu.Lock()
	recordedHTTP := slices.Clone(httpCalls)
	httpMu.Unlock()
	smtpMu.Lock()
	recordedEmails := slices.Clone(emails)
	smtpMu.Unlock()

	res := EffectsResult{
		ExitCode:    exitCode,
		Stdout:      outBuf.String(),
		Stderr:      errBuf.String(),
		HTTPCalls:   recordedHTTP,
		Emails:      recordedEmails,
		FileChanges: fileChanges,
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(encoded))
	return err
}

func serveFakeSMTP(ctx context.Context, ln net.Listener, mu *sync.Mutex, out *[]RecordedEmail) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go handleSMTPConn(ctx, conn, mu, out)
	}
}

func handleSMTPConn(ctx context.Context, conn net.Conn, mu *sync.Mutex, out *[]RecordedEmail) {
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	writer := bufio.NewWriter(conn)
	reader := bufio.NewReader(conn)
	writeLine := func(s string) {
		_, _ = writer.WriteString(s + "\r\n")
		_ = writer.Flush()
	}
	writeLine("220 go-anything-smtp ready")

	var current RecordedEmail
	inData := false
	var dataBuf strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if inData {
			if trimmed == "." {
				current.Data = strings.TrimSpace(dataBuf.String())
				mu.Lock()
				*out = append(*out, current)
				mu.Unlock()
				current = RecordedEmail{}
				dataBuf.Reset()
				inData = false
				writeLine("250 OK")
				continue
			}
			dataBuf.WriteString(trimmed)
			dataBuf.WriteByte('\n')
			continue
		}
		upper := strings.ToUpper(trimmed)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			writeLine("250 go-anything-smtp")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			current.From = strings.Trim(strings.TrimSpace(trimmed[10:]), "<>")
			writeLine("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			current.To = append(current.To, strings.Trim(strings.TrimSpace(trimmed[8:]), "<>"))
			writeLine("250 OK")
		case upper == "DATA":
			inData = true
			writeLine("354 End data with <CR><LF>.<CR><LF>")
		case upper == "RSET":
			current = RecordedEmail{}
			writeLine("250 OK")
		case upper == "QUIT":
			writeLine("221 Bye")
			return
		default:
			writeLine("250 OK")
		}
	}
}

func snapshotDirHashes(dir string) (map[string]string, error) {
	out := make(map[string]string)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = digest(data)
		return nil
	})
	return out, err
}

func diffDirSnapshots(before, after map[string]string) []FileChange {
	keys := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		keys[k] = struct{}{}
	}
	for k := range after {
		keys[k] = struct{}{}
	}
	changes := []FileChange{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		b, okB := before[k]
		a, okA := after[k]
		switch {
		case !okB && okA:
			changes = append(changes, FileChange{Path: k, Action: "created", SHA256: a})
		case okB && !okA:
			changes = append(changes, FileChange{Path: k, Action: "deleted"})
		case b != a:
			changes = append(changes, FileChange{Path: k, Action: "modified", SHA256: a})
		}
	}
	return changes
}
