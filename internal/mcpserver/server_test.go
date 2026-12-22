package mcpserver_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/erwin-rs/go-anything/internal/mcpserver"
	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPAppToolsInMemory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh fixtures")
	}
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n", 0o600)
	writeFile(t, root, "ok.sh", "#!/bin/sh\nprintf 'hello\\n'\n", 0o700)
	writeFile(t, root, "diff.sh", "#!/bin/sh\nprintf 'world\\n'\n", 0o700)

	writeJSON(t, root, "checks/unit.json", map[string]any{
		"version": 1,
		"unit":    "api",
		"cases": []map[string]any{{
			"id":        "basic",
			"baseline":  map[string]any{"argv": []string{"./ok.sh"}},
			"candidate": map[string]any{"argv": []string{"./ok.sh"}},
		}},
	})
	writeJSON(t, root, "checks/full.json", map[string]any{
		"version": 1,
		"unit":    "full",
		"cases": []map[string]any{{
			"id":        "journey",
			"baseline":  map[string]any{"argv": []string{"./ok.sh"}},
			"candidate": map[string]any{"argv": []string{"./diff.sh"}},
		}},
	})
	writeJSON(t, root, "migration-app.json", map[string]any{
		"version":     1,
		"app":         "demo",
		"units":       []map[string]any{{"id": "api", "manifest": "checks/unit.json"}},
		"integration": map[string]any{"id": "full", "manifest": "checks/full.json"},
	})

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	server, closeRoot, err := mcpserver.NewServer(ctx, root, "1.0.0-test", true)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = closeRoot() })

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- server.Run(ctx, serverTransport)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		<-serverErr
	})

	// Strict schema must reject unknown properties and invalid side values.
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"app_capture", map[string]any{"side": "invalid"}, "side"},
		{"app_capture", map[string]any{"side": "baseline", "extra": true}, "extra"},
		{"app_gate", map[string]any{"root": root}, "root"},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err != nil || !res.IsError {
			t.Fatalf("%s(%v): expected tool error, got res=%+v err=%v", tc.tool, tc.args, res, err)
		}
		txt, ok := res.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(txt.Text, tc.want) {
			t.Fatalf("%s(%v): expected error mentioning %q, got %v", tc.tool, tc.args, tc.want, res.Content[0])
		}
	}

	// Capture both sides via app_capture and verify via app_gate.
	for _, side := range []string{"baseline", "candidate"} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "app_capture",
			Arguments: map[string]any{"side": side},
		})
		if err != nil || res.IsError {
			t.Fatalf("app_capture(%s) failed: %+v (%v)", side, res, err)
		}
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "app_gate"})
	if err != nil || res.IsError {
		t.Fatalf("app_gate failed: %+v (%v)", res, err)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var status migrate.AppStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	if status.Ready || status.Next != "full" || status.Integration.State != "mismatch" {
		t.Fatalf("unexpected app_gate status: %+v", status)
	}

	// Fix integration candidate and verify app_verify returns ready=true.
	writeJSON(t, root, "checks/full.json", map[string]any{
		"version": 1,
		"unit":    "full",
		"cases": []map[string]any{{
			"id":        "journey",
			"baseline":  map[string]any{"argv": []string{"./ok.sh"}},
			"candidate": map[string]any{"argv": []string{"./ok.sh"}},
		}},
	})
	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "app_verify"})
	if err != nil || res.IsError {
		t.Fatalf("app_verify failed: %+v (%v)", res, err)
	}
	raw, err = json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	if !status.Ready || status.ExitCode() != 0 {
		t.Fatalf("expected app_verify ready, got %+v", status)
	}
}

func writeFile(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func writeJSON(t *testing.T, root, rel string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, rel, string(b), 0o600)
}
