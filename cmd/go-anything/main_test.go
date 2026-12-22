package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResolveVersion(t *testing.T) {
	cases := []struct {
		override, main, want string
	}{
		{"", "", defaultVersion},
		{"", "(devel)", defaultVersion},
		{"", "v0.0.0-20261222185322-c4c4057da0b9", defaultVersion},
		{"", "v0.3.1-0.20261222185322-c4c4057da0b9+dirty", defaultVersion},
		{"", "v1.2.3", "1.2.3"},
		{"", "v1.2.3-rc.1", "1.2.3-rc.1"},
		{"v2.0.0", "v0.0.0-20261222185322-c4c4057da0b9", "2.0.0"},
	}
	for _, tc := range cases {
		if got := resolveVersion(tc.override, tc.main); got != tc.want {
			t.Errorf("resolveVersion(%q, %q) = %q, want %q", tc.override, tc.main, got, tc.want)
		}
	}
}

func TestBinary(t *testing.T) {
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "go-anything"+filepath.Ext(self))
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build go-anything: %v\n%s", err, output)
	}

	t.Run("CLI", func(t *testing.T) {
		root := fixtureProject(t, self, "migration.json", "fixed")
		var inventory migrate.InventoryResult
		decode(t, runBinary(t, binary, root, 0, "", "inventory"), &inventory)
		if !slices.Contains(inventory.Languages, migrate.LanguageCount{Language: "Go", Files: 1}) {
			t.Fatalf("unexpected inventory: %+v", inventory)
		}
		for _, command := range []string{"version", "--version"} {
			if got := runBinary(t, binary, root, 0, "", command); string(got) != currentVersion()+"\n" {
				t.Fatalf("unexpected %s output: %s", command, got)
			}
		}
		for _, args := range [][]string{nil, {"help"}, {"--help"}, {"help", "capture"}, {"mcp", "--help"}, {"skill", "--help"}} {
			if got := runBinary(t, binary, root, 0, "", args...); !bytes.Contains(got, []byte("Usage: go-anything")) {
				t.Fatalf("unexpected %v help: %s", args, got)
			}
		}
		guide := string(runBinary(t, binary, root, 0, "", "skill"))
		for _, link := range []string{"https://laravel.com/go/docs/installation", "go-anything explain laravel-go"} {
			if !strings.Contains(guide, link) {
				t.Fatalf("skill is missing %s", link)
			}
		}
		runBinary(t, binary, root, 2, "unknown command", "unknown")
		runBinary(t, binary, root, 2, "unexpected argument", "inventory", "file")
		runBinary(t, binary, root, 2, "provided but not defined", "inventory", "--allow-exec")
		runBinary(t, binary, root, 2, "--side must be baseline or candidate", "capture")
		runBinary(t, binary, root, 2, "evidence", "gate")
		runBinary(t, binary, root, 2, "project root", "mcp", "--root", "missing")
		runBinary(t, binary, root, 2, "must stay within", "compare", "--manifest", "../migration.json")

		for _, side := range []string{"baseline", "candidate"} {
			var capture migrate.CaptureResult
			decode(t, runBinary(t, binary, root, 0, "", "capture", "--side", side), &capture)
			if capture.Side != side || len(capture.Cases) != 1 || capture.Cases[0].ExitCode != 7 {
				t.Fatalf("unexpected capture: %+v", capture)
			}
		}
		for _, command := range []struct {
			name string
			code int
		}{{"compare", 0}, {"gate", 1}} {
			var comparison migrate.Comparison
			decode(t, runBinary(t, binary, root, command.code, "", command.name), &comparison)
			assertComparison(t, comparison, false)
		}
		writeFixtureFile(t, root, "control.txt", "matching output", 0o600)
		runBinary(t, binary, root, 2, "stale", "gate")
		runBinary(t, binary, root, 0, "", "capture", "--side", "candidate")
		var comparison migrate.Comparison
		decode(t, runBinary(t, binary, filepath.Dir(root), 0, "", "gate", "--root", filepath.Base(root), "--manifest", "migration.json"), &comparison)
		assertComparison(t, comparison, true)
	})

	t.Run("HTTP migration", func(t *testing.T) {
		if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			t.Skip("the example uses POSIX tools and is checked on Linux and macOS")
		}
		if err := exec.CommandContext(t.Context(), "node", "-e", "if (!globalThis.fetch) process.exit(1)").Run(); err != nil {
			t.Skip("the example requires Node.js with fetch")
		}
		script := filepath.Join("..", "..", "examples", "node-http-to-go", "verify.sh")
		if output, err := exec.CommandContext(t.Context(), "sh", script, binary).CombinedOutput(); err != nil {
			t.Fatalf("verify HTTP migration: %v\n%s", err, output)
		}
	})

	t.Run("MCP default", func(t *testing.T) {
		root := fixtureProject(t, self, "migration.json", "fixed")
		session, ctx := connectToolSession(t, binary, root)
		assertTools(t, session, ctx, false)
		const uri = "go-anything://workflow/skill"
		resources, err := session.ListResources(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		hasSkill := slices.ContainsFunc(resources.Resources, func(r *mcp.Resource) bool { return r.URI == uri })
		hasLaravel := slices.ContainsFunc(resources.Resources, func(r *mcp.Resource) bool { return r.URI == "go-anything://docs/laravel-go" })
		if !hasSkill || !hasLaravel {
			t.Fatalf("unexpected MCP resources: %+v", resources)
		}
		assertToolError(t, session, ctx, "app_status", map[string]any{"plan": "../migration-app.json"}, "must stay within")
		guide, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatal(err)
		}
		if len(guide.Contents) != 1 || guide.Contents[0].MIMEType != "text/markdown" ||
			guide.Contents[0].Text != string(runBinary(t, binary, root, 0, "", "skill")) {
			t.Fatal("MCP did not serve the CLI migration skill")
		}
		inventory := callResult[migrate.InventoryResult](t, session, ctx, "inventory", nil)
		if !slices.Contains(inventory.Languages, migrate.LanguageCount{Language: "Go", Files: 1}) {
			t.Fatalf("unexpected inventory: %+v", inventory)
		}
		args := map[string]any{"side": "baseline"}
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "capture", Arguments: args})
		if err == nil || !strings.Contains(err.Error(), "unknown tool") {
			t.Fatalf("default server did not deny direct capture: %v, %v", result, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".go-anything")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("default server created evidence or failed to check for it: %v", err)
		}
		assertToolError(t, session, ctx, "inventory", map[string]any{"root": t.TempDir()}, "root")
		assertToolError(t, session, ctx, "gate", nil, "evidence")
	})

	t.Run("MCP execution opt-in", func(t *testing.T) {
		root := fixtureProject(t, self, "migration.json", "fixed")
		session, ctx := connectToolSession(t, binary, root, "--allow-exec")
		assertTools(t, session, ctx, true)
		assertToolError(t, session, ctx, "capture", nil, "side")
		assertToolError(t, session, ctx, "capture", map[string]any{"side": "other"}, "side")
		assertToolError(t, session, ctx, "capture", map[string]any{"side": "baseline", "root": t.TempDir()}, "root")
		assertToolError(t, session, ctx, "compare", map[string]any{"root": t.TempDir()}, "root")
		assertToolError(t, session, ctx, "compare", map[string]any{"manifest": filepath.Join(root, "migration.json")}, "must stay within")
		for _, side := range []string{"baseline", "candidate"} {
			capture := callResult[migrate.CaptureResult](t, session, ctx, "capture", map[string]any{"side": side})
			if capture.Side != side || len(capture.Cases) != 1 || capture.Cases[0].ExitCode != 7 {
				t.Fatalf("unexpected capture: %+v", capture)
			}
		}
		assertComparison(t, callResult[migrate.Comparison](t, session, ctx, "compare", nil), false)
		assertComparison(t, callResult[migrate.Comparison](t, session, ctx, "gate", nil), false)
		writeFixtureFile(t, root, "control.txt", "matching output", 0o600)
		assertToolError(t, session, ctx, "gate", nil, "stale")
		callResult[migrate.CaptureResult](t, session, ctx, "capture", map[string]any{"manifest": "migration.json", "side": "candidate"})
		assertComparison(t, callResult[migrate.Comparison](t, session, ctx, "gate", nil), true)

		if runtime.GOOS != "windows" {
			if err := os.Rename(root, filepath.Join(t.TempDir(), "original")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			assertToolError(t, session, ctx, "inventory", nil, "project root changed")
			assertToolError(t, session, ctx, "gate", nil, "project root changed")
			assertToolError(t, session, ctx, "capture", map[string]any{"side": "baseline"}, "project root changed")
		}
	})

	t.Run("MCP cancellation", func(t *testing.T) {
		root := fixtureProject(t, self, "slow.json", "park")
		session, ctx := connectToolSession(t, binary, root, "--allow-exec")
		callCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		response := make(chan error, 1)
		go func() {
			_, err := session.CallTool(callCtx, &mcp.CallToolParams{
				Name: "capture", Arguments: map[string]any{"manifest": "slow.json", "side": "baseline"},
			})
			response <- err
		}()

		var address string
		await(t, "capture subprocess to listen", func() bool {
			data, err := os.ReadFile(filepath.Join(root, "address"))
			address = string(data)
			return err == nil && canDial(address)
		})
		cancel()
		select {
		case err := <-response:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("capture request did not return cancellation: %v", err)
			}
		case <-ctx.Done():
			t.Fatalf("capture request did not finish: %v", ctx.Err())
		}
		await(t, "capture subprocess to exit after cancellation", func() bool { return !canDial(address) })
		if _, err := os.Stat(filepath.Join(root, ".go-anything")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cancelled capture created evidence or failed to check for it: %v", err)
		}
		callResult[migrate.InventoryResult](t, session, ctx, "inventory", nil)
	})
}

func runBinary(t *testing.T, binary, dir string, status int, message string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	command.Dir = dir
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.Output()
	code := 0
	if err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("run %v: %v", args, err)
		}
		code = exit.ExitCode()
	}
	if code != status || (message == "" && stderr.Len() != 0) || !strings.Contains(stderr.String(), message) || (status == 2 && len(stdout) != 0) {
		t.Fatalf("%v exit %d, want %d (stderr containing %q)\nstdout: %s\nstderr: %s", args, code, status, message, stdout, stderr.String())
	}
	return stdout
}

func connectToolSession(t *testing.T, binary, root string, options ...string) (*mcp.ClientSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.Command(binary, append([]string{"mcp", "--root", filepath.Base(root)}, options...)...)
	cmd.Dir = filepath.Dir(root)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "go-anything-test", Version: "0.2.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	if info := session.InitializeResult().ServerInfo; info.Name != "go-anything" || info.Version != currentVersion() {
		t.Fatalf("unexpected MCP server: %+v", info)
	}
	return session, ctx
}

func assertTools(t *testing.T, session *mcp.ClientSession, ctx context.Context, allowExec bool) {
	t.Helper()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		executes := slices.Contains([]string{"capture", "app_capture", "app_verify"}, tool.Name)
		hints := tool.Annotations
		if hints == nil || hints.ReadOnlyHint == executes || hints.IdempotentHint == executes ||
			hints.DestructiveHint == nil || *hints.DestructiveHint != executes || hints.OpenWorldHint == nil || *hints.OpenWorldHint != executes || tool.OutputSchema == nil {
			t.Fatalf("unexpected tool metadata for %s: %+v", tool.Name, tool)
		}
	}
	want := []string{"analyze", "app_gate", "app_status", "compare", "contract", "diff", "doctor", "gate", "inventory", "next", "obligations_check", "rules"}
	if allowExec {
		want = append(want, "app_capture", "app_verify", "capture")
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("got tools %v, want %v", names, want)
	}
}

func assertToolError(t *testing.T, session *mcp.ClientSession, ctx context.Context, name string, args any, message string) {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("expected tool error from %s: %v, %v", name, result, err)
	}
	if content, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(content.Text, message) {
		t.Fatalf("expected %s error mentioning %q: %v", name, message, result.Content[0])
	}
}

func callResult[T any](t *testing.T, session *mcp.ClientSession, ctx context.Context, name string, args any) T {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || result.IsError || result.StructuredContent == nil {
		t.Fatalf("expected structured success from %s: %v, %v", name, result, err)
	}
	jsonResult, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("expected a JSON text fallback from %s: %v", name, result.Content)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !json.Valid([]byte(content.Text)) {
		t.Fatalf("invalid JSON text fallback from %s: %v", name, result.Content[0])
	}
	if name == "gate" && !bytes.Contains(jsonResult, []byte(`"ready":`)) {
		t.Fatalf("gate omitted readiness: %s", jsonResult)
	}
	var decoded T
	decode(t, jsonResult, &decoded)
	return decoded
}

func assertComparison(t *testing.T, comparison migrate.Comparison, ready bool) {
	t.Helper()
	var mismatches []string
	if !ready {
		mismatches = []string{"stdout"}
	}
	if comparison.Ready != ready || comparison.Unit != "demo" || len(comparison.Cases) != 1 ||
		comparison.Cases[0].ID != "example" || !slices.Equal(comparison.Cases[0].Mismatches, mismatches) {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
}

func fixtureProject(t *testing.T, self, manifestName, baselineMode string) string {
	t.Helper()
	root := t.TempDir()
	helper := "helper" + filepath.Ext(self)
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, helper), program, 0o700); err != nil {
		t.Fatal(err)
	}
	argv := func(mode string) []string {
		return []string{"./" + helper, "-test.run=^TestFixtureSubprocess$", "--", "go-anything-fixture", mode}
	}
	manifest, err := json.Marshal(map[string]any{
		"version": 1, "unit": "demo", "cases": []map[string]any{{
			"id": "example", "timeout_ms": 10_000,
			"baseline":  map[string]any{"argv": argv(baselineMode)},
			"candidate": map[string]any{"argv": argv("control"), "inputs": []string{"control.txt"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, root, manifestName, string(manifest), 0o600)
	writeFixtureFile(t, root, "main.go", "package main\n", 0o600)
	writeFixtureFile(t, root, "control.txt", "divergent output", 0o600)
	return root
}

func writeFixtureFile(t *testing.T, root, name, contents string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

func decode(t *testing.T, data []byte, result any) {
	t.Helper()
	if err := json.Unmarshal(data, result); err != nil {
		t.Fatalf("invalid JSON from binary: %v\n%s", err, data)
	}
}

func await(t *testing.T, description string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func canDial(address string) bool {
	connection, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

func TestFixtureSubprocess(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) != index+3 || os.Args[index+1] != "go-anything-fixture" {
		return
	}
	output := "matching output"
	switch os.Args[index+2] {
	case "control":
		data, err := os.ReadFile("control.txt")
		if err != nil {
			t.Fatal(err)
		}
		output = string(data)
	case "park":
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		writeFixtureFile(t, ".", "address", listener.Addr().String(), 0o600)
		for {
			connection, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			_ = connection.Close()
		}
	}
	fmt.Fprintln(os.Stdout, output)
	fmt.Fprintln(os.Stderr, "known diagnostic")
	os.Exit(7)
}
