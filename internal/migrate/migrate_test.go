package migrate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const fixtureManifest = "migration.json"

func TestCaptureAndCompare(t *testing.T) {
	root, command := fixture(t)
	m := fixtureSpec(command("echo"), command("echo"))
	m.Cases[0].Stdin = "input\x00\r\n"
	m.Cases = append(m.Cases, scenario{ID: "second", Baseline: command("quiet"), Candidate: command("different")})
	writeJSON(t, root, fixtureManifest, m)

	baseline := capture(t, root, "baseline")
	if baseline.Unit != m.Unit || baseline.Evidence != ".go-anything/example/baseline.json" ||
		baseline.Cases[0] != (CaptureCase{ID: "first", ExitCode: 7, StdoutBytes: len(m.Cases[0].Stdin) + 4, StderrBytes: 4}) {
		t.Fatalf("unexpected baseline summary %#v", baseline)
	}
	artifactData := readFile(t, root, baseline.Evidence)
	var artifact evidence
	if err := json.Unmarshal(artifactData, &artifact); err != nil {
		t.Fatal(err)
	}
	stdout, err := base64.StdEncoding.DecodeString(*artifact.Cases[0].Stdout)
	if err != nil || !bytes.Equal(stdout, append([]byte{0, 255, '\r', '\n'}, m.Cases[0].Stdin...)) {
		t.Fatalf("stdout did not round trip, got %q (%v)", stdout, err)
	}
	if len(artifact.Inputs) != 1 || artifact.Inputs[0].Path != strings.TrimPrefix(command("echo").Argv[0], "./") {
		t.Fatalf("explicit executable fingerprint missing, got %v", artifact.Inputs)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{
			baseline.Evidence: 0o600, ".go-anything": 0o700, ".go-anything/example": 0o700,
		} {
			info, err := os.Stat(filepath.Join(root, path))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Errorf("%q permissions = %o, want %o", path, info.Mode().Perm(), want)
			}
		}
	}
	if _, err := Compare(t.Context(), root, fixtureManifest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing evidence: %v", err)
	}

	capture(t, root, "candidate")
	comp, err := Compare(t.Context(), root, fixtureManifest)
	if err != nil || comp.Ready || comp.Unit != m.Unit || len(comp.Cases) != 2 ||
		len(comp.Cases[0].Mismatches) != 0 ||
		!slices.Equal(comp.Cases[1].Mismatches, []string{"stdout", "stderr", "exit_code"}) {
		t.Fatalf("unexpected comparison %#v (%v)", comp, err)
	}

	m.Cases[1].Candidate = m.Cases[1].Baseline
	writeJSON(t, root, fixtureManifest, m)
	compareError(t, root, "manifest changed")
	capture(t, root, "baseline")
	capture(t, root, "candidate")
	comp, err = Compare(t.Context(), root, fixtureManifest)
	if err != nil || !comp.Ready {
		t.Fatalf("expected ready with matching nonzero exits, got %#v (%v)", comp, err)
	}
}

func TestCaptureBeforeCandidateBuildAndPATHResolution(t *testing.T) {
	root, command := fixture(t)
	helper := strings.TrimPrefix(command("quiet").Argv[0], "./")
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))

	baseline := command("echo")
	baseline.Argv[0] = helper
	candidate := command("echo")
	candidate.Dir = "future"
	m := fixtureSpec(baseline, candidate)
	writeJSON(t, root, fixtureManifest, m)
	capture(t, root, "baseline")
	if _, err := Capture(t.Context(), root, fixtureManifest, "candidate"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbuilt candidate error = %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "future"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, filepath.Join("future", helper), readFile(t, root, helper), 0o700)
	capture(t, root, "candidate")
	// Comparison checks recorded project inputs and does not launch PATH tools.
	t.Setenv("PATH", "")
	comp, err := Compare(t.Context(), root, fixtureManifest)
	if err != nil || !comp.Ready {
		t.Fatalf("expected ready, got %#v (%v)", comp, err)
	}
}

func TestRelativePATHUsesCallerWorkingDirectory(t *testing.T) {
	root, command := fixture(t)
	baseline := command("echo")
	helper := strings.TrimPrefix(baseline.Argv[0], "./")
	writeFile(t, root, filepath.Join("caller-bin", helper), readFile(t, root, helper), 0o700)
	if err := os.Mkdir(filepath.Join(root, "scenario"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("PATH", "caller-bin")
	t.Setenv("GODEBUG", "execerrdot=0")
	baseline.Argv[0] = helper
	baseline.Dir = "scenario"
	writeJSON(t, root, fixtureManifest, fixtureSpec(baseline, command("echo")))
	capture(t, root, "baseline")
	capture(t, root, "candidate")
	comp, err := Compare(t.Context(), root, fixtureManifest)
	if err != nil || !comp.Ready {
		t.Fatalf("expected ready, got %#v (%v)", comp, err)
	}
}

func TestCompareRejectsRetargetedProjectPaths(t *testing.T) {
	t.Run("working directory", func(t *testing.T) {
		root, command := fixture(t)
		helper := strings.TrimPrefix(command("quiet").Argv[0], "./")
		t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
		for _, name := range []string{"first", "second"} {
			if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		symlink(t, root, "current", "first")
		baseline := command("quiet")
		baseline.Argv[0] = helper
		baseline.Dir = "current"
		writeJSON(t, root, fixtureManifest, fixtureSpec(baseline, command("quiet")))
		capture(t, root, "baseline")
		capture(t, root, "candidate")

		if err := os.Remove(filepath.Join(root, "current")); err != nil {
			t.Fatal(err)
		}
		symlink(t, root, "current", "second")
		compareError(t, root, "working directory changed")
	})

	t.Run("local executable", func(t *testing.T) {
		root, command := fixture(t)
		baseline := command("quiet")
		helper := strings.TrimPrefix(baseline.Argv[0], "./")
		copyName := "second" + filepath.Ext(helper)
		link := "current" + filepath.Ext(helper)
		writeFile(t, root, copyName, readFile(t, root, helper), 0o700)
		symlink(t, root, link, helper)
		baseline.Argv[0] = "./" + link
		writeJSON(t, root, fixtureManifest, fixtureSpec(baseline, command("quiet")))
		capture(t, root, "baseline")
		capture(t, root, "candidate")

		if err := os.Remove(filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
		symlink(t, root, link, copyName)
		compareError(t, root, "local executable changed")
	})
}

func TestCapturePreservesShebangExecutableSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix shebang execution")
	}
	root, command := fixture(t)
	writeFile(t, root, "real/probe.sh", []byte("#!/bin/sh\nprintf '%s' \"$0\"\n"), 0o700)
	if err := os.Mkdir(filepath.Join(root, "real", "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	symlink(t, root, "current", "real/nested")
	baseline := commandSpec{Argv: []string{".././probe.sh"}, Dir: "current"}
	writeJSON(t, root, fixtureManifest, fixtureSpec(baseline, command("quiet")))
	result := capture(t, root, "baseline")

	var artifact evidence
	if err := json.Unmarshal(readFile(t, root, result.Evidence), &artifact); err != nil {
		t.Fatal(err)
	}
	recorded := artifact.Cases[0]
	stdout, err := base64.StdEncoding.DecodeString(*recorded.Stdout)
	if err != nil || string(stdout) != baseline.Argv[0] || recorded.Dir != "real/nested" || recorded.Executable != "real/probe.sh" ||
		len(artifact.Inputs) != 1 || artifact.Inputs[0].Path != "real/probe.sh" {
		t.Fatalf("incorrect shebang observation or project paths: %q %#v %v", stdout, recorded.projectPaths, err)
	}
}

func TestWindowsExplicitExecutableRejectsPATHEXTSubstitution(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows PATHEXT lookup")
	}
	root, command := fixture(t)
	baseline := command("controlled")
	helper := strings.TrimPrefix(baseline.Argv[0], "./")
	data := readFile(t, root, helper)
	writeFile(t, root, "tool", data, 0o700)
	writeFile(t, root, "tool.exe", data, 0o700)
	writeFile(t, root, "tool.exe.com", data, 0o700)
	for _, test := range []struct {
		path, pathext string
	}{
		{"./tool", ".EXE"},
		{"./tool.exe", ".COM"},
	} {
		baseline.Argv[0] = test.path
		t.Setenv("PATHEXT", test.pathext)
		writeJSON(t, root, fixtureManifest, fixtureSpec(baseline, command("quiet")))
		if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil || !strings.Contains(err.Error(), "PATHEXT") {
			t.Fatalf("expected PATHEXT error for %q, got %v", test.path, err)
		}
		if _, err := os.Stat(filepath.Join(root, "runs")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ran a substitute executable for %q, stat error = %v", test.path, err)
		}
	}
}

func TestCaptureFailuresPreserveEvidence(t *testing.T) {
	root, command := fixture(t)
	m := fixtureSpec(command("controlled"), command("quiet"))
	m.Cases[0].TimeoutMS = new(450)
	writeJSON(t, root, fixtureManifest, m)
	good := capture(t, root, "baseline")
	previous := readFile(t, root, good.Evidence)
	if count := string(readFile(t, root, "runs")); count != "xx" {
		t.Fatalf("each observation should run twice, got %q", count)
	}

	table := []struct {
		mode string
		want string
	}{
		{"unstable", "unstable"},
		{"flood", "stdout exceeds"},
		{"stderr-flood", "stderr exceeds"},
		{"sleep", "deadline exceeded"},
	}
	if runtime.GOOS != "windows" {
		table = append(table, struct{ mode, want string }{"signal", "signal"})
	}
	for _, test := range table {
		t.Run(test.mode, func(t *testing.T) {
			writeFile(t, root, "control", []byte(test.mode), 0o600)
			start := time.Now()
			_, err := Capture(t.Context(), root, fixtureManifest, "baseline")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q error, got %v", test.want, err)
			}
			if time.Since(start) > 3*time.Second {
				t.Fatal("failed capture exceeded its deadline budget")
			}
			if current := readFile(t, root, good.Evidence); !bytes.Equal(current, previous) {
				t.Fatal("failed capture replaced good evidence")
			}
		})
	}
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Capture(ctx, root, fixtureManifest, "baseline"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled capture error = %v", err)
		}
	})
	t.Run("launch", func(t *testing.T) {
		m.Cases[0].Baseline.Argv[0] = "go-anything-missing-command-728ab342"
		writeJSON(t, root, fixtureManifest, m)
		_, err := Capture(t.Context(), root, fixtureManifest, "baseline")
		if err == nil || !strings.Contains(err.Error(), "launch") {
			t.Fatalf("launch error = %v", err)
		}
		if current := readFile(t, root, good.Evidence); !bytes.Equal(current, previous) {
			t.Fatal("launch error replaced good evidence")
		}
	})
}

func TestNonzeroExitWithIncompleteOutputIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's inherited executable can remain locked on Windows")
	}
	root, command := fixture(t)
	m := fixtureSpec(command("retained-output"), command("quiet"))
	m.Cases[0].TimeoutMS = new(450)
	writeJSON(t, root, fixtureManifest, m)
	_, err := Capture(t.Context(), root, fixtureManifest, "baseline")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an inherited output pipe must fail, got %v", err)
	}
}

func TestInputAndManifestDrift(t *testing.T) {
	root, command := fixture(t)
	m := fixtureSpec(command("quiet"), command("quiet"))
	m.Cases[0].Baseline.Inputs = []string{"payload.txt"}
	writeFile(t, root, "payload.txt", []byte("payload"), 0o600)
	writeJSON(t, root, fixtureManifest, m)
	capture(t, root, "baseline")
	capture(t, root, "candidate")

	data := readFile(t, root, fixtureManifest)
	writeFile(t, root, fixtureManifest, append(bytes.Clone(data), ' '), 0o600)
	compareError(t, root, "manifest changed")
	writeFile(t, root, fixtureManifest, data, 0o600)

	writeFile(t, root, "payload.txt", []byte("changed"), 0o600)
	compareError(t, root, "input fingerprints")
	capture(t, root, "baseline")

	executable := strings.TrimPrefix(m.Cases[0].Candidate.Argv[0], "./")
	writeFile(t, root, "replacement", []byte("changed"), 0o700)
	if err := os.Rename(filepath.Join(root, "replacement"), filepath.Join(root, executable)); err != nil {
		t.Fatal(err)
	}
	compareError(t, root, "input fingerprints")
}

func TestInputDriftDuringCapture(t *testing.T) {
	root, command := fixture(t)
	baseline := command("controlled")
	baseline.Inputs = []string{"payload.txt"}
	m := fixtureSpec(baseline, command("echo"))
	writeFile(t, root, "payload.txt", []byte("payload"), 0o600)
	writeJSON(t, root, fixtureManifest, m)
	good := capture(t, root, "baseline")
	previous := readFile(t, root, good.Evidence)
	writeFile(t, root, "control", []byte("mutate-input"), 0o600)
	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil || !strings.Contains(err.Error(), "inputs changed") {
		t.Fatalf("expected capture-time input drift error, got %v", err)
	}
	if current := readFile(t, root, good.Evidence); !bytes.Equal(current, previous) {
		t.Fatal("input drift replaced good evidence")
	}
}

func TestCompareRejectsConflictingSharedInputFingerprints(t *testing.T) {
	root, command := fixture(t)
	spec := command("quiet")
	spec.Inputs = []string{"shared.txt"}
	writeJSON(t, root, fixtureManifest, fixtureSpec(spec, spec))
	writeFile(t, root, "shared.txt", []byte("first"), 0o600)
	capture(t, root, "baseline")
	writeFile(t, root, "shared.txt", []byte("second"), 0o600)
	capture(t, root, "candidate")
	compareError(t, root, "baseline evidence input fingerprints")
	writeFile(t, root, "shared.txt", []byte("first"), 0o600)
	compareError(t, root, "candidate evidence input fingerprints")
}

func TestSnapshotHashesFileAliasesOnce(t *testing.T) {
	for _, link := range []string{"symbolic", "hard"} {
		t.Run(link, func(t *testing.T) {
			root := t.TempDir()
			payload := []byte("same input bytes")
			writeFile(t, root, "input.txt", payload, 0o600)
			if link == "symbolic" {
				symlink(t, root, "alias.txt", "input.txt")
			} else if err := os.Link(filepath.Join(root, "input.txt"), filepath.Join(root, "alias.txt")); err != nil {
				t.Skipf("cannot create hard link: %v", err)
			}
			project, err := openProject(root)
			if err != nil {
				t.Fatal(err)
			}
			defer project.Close()
			got, err := takeSnapshot(t.Context(), project, []string{"alias.txt", "input.txt"}, int64(len(payload)))
			want := []fingerprint{
				{Path: "alias.txt", SHA256: digest(payload)},
				{Path: "input.txt", SHA256: digest(payload)},
			}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("expected one read under exact budget with both names retained, got %#v (%v)", got, err)
			}
		})
	}
}

func TestVerifyManifestReopensExactBytes(t *testing.T) {
	root, command := fixture(t)
	writeJSON(t, root, fixtureManifest, fixtureSpec(command("quiet"), command("quiet")))
	project, err := openProject(root)
	if err != nil {
		t.Fatal(err)
	}
	defer project.Close()
	_, hash, err := loadManifest(project, fixtureManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyManifest(project, fixtureManifest, hash); err != nil {
		t.Fatal(err)
	}
	data := readFile(t, root, fixtureManifest)
	writeFile(t, root, fixtureManifest, append(data, '\n'), 0o600)
	if err := verifyManifest(project, fixtureManifest, hash); err == nil || !strings.Contains(err.Error(), "manifest changed") {
		t.Fatalf("expected a changed manifest error, got %v", err)
	}
}

func TestCorruptEvidence(t *testing.T) {
	root, command := fixture(t)
	m := fixtureSpec(command("quiet"), command("quiet"))
	m.Cases = append(m.Cases, scenario{ID: "second", Baseline: command("quiet"), Candidate: command("quiet")})
	writeJSON(t, root, fixtureManifest, m)
	capture(t, root, "baseline")
	result := capture(t, root, "candidate")
	original := readFile(t, root, result.Evidence)

	t.Run("valid-base64-with-changed-content", func(t *testing.T) {
		var artifact evidence
		if err := json.Unmarshal(original, &artifact); err != nil {
			t.Fatal(err)
		}
		artifact.Cases[0].Stdout = new(base64.StdEncoding.EncodeToString([]byte("changed")))
		writeJSON(t, root, result.Evidence, artifact)
		compareError(t, root, "checksum")
	})

	for _, test := range []struct {
		name string
		edit func(*evidence)
	}{
		{"version", func(a *evidence) { a.Version++ }},
		{"side", func(a *evidence) { a.Side = "baseline" }},
		{"unit", func(a *evidence) { a.Unit = "other" }},
		{"digest", func(a *evidence) { a.ManifestSHA256 = strings.Repeat("z", 64) }},
		{"missing-case", func(a *evidence) { a.Cases = a.Cases[:1] }},
		{"reordered", func(a *evidence) { a.Cases[0], a.Cases[1] = a.Cases[1], a.Cases[0] }},
		{"repeated", func(a *evidence) { a.Cases[1] = a.Cases[0] }},
		{"bad-base64", func(a *evidence) { a.Cases[0].Stdout = new("=?") }},
		{"incomplete", func(a *evidence) { a.Cases[0].ExitCode = nil }},
		{"negative-exit", func(a *evidence) { a.Cases[0].ExitCode = new(-1) }},
		{"empty-input-list", func(a *evidence) { a.Inputs = []fingerprint{} }},
		{"duplicate-input", func(a *evidence) { a.Inputs = append(a.Inputs, a.Inputs[0]) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			var artifact evidence
			if err := json.Unmarshal(original, &artifact); err != nil {
				t.Fatal(err)
			}
			test.edit(&artifact)
			writeJSON(t, root, result.Evidence, artifact)
			compareError(t, root, "candidate evidence")
		})
	}

	for _, test := range []struct {
		name string
		data []byte
	}{
		{"duplicate-key", append([]byte(`{"version":2,`), original[1:]...)},
		{"case-folded-key", bytes.Replace(original, []byte(`"stdout"`), []byte(`"STDOUT"`), 1)},
		{"missing-key", bytes.Replace(original, []byte(`"exit_code":0,`), nil, 1)},
		{"unknown-key", append([]byte(`{"unknown":true,`), original[1:]...)},
		{"trailing", append(bytes.Clone(original), []byte("{}")...)},
	} {
		t.Run(test.name, func(t *testing.T) {
			writeFile(t, root, result.Evidence, test.data, 0o600)
			compareError(t, root, "candidate evidence")
		})
	}
}

func TestManifestValidationBeforeExecution(t *testing.T) {
	root, command := fixture(t)
	for _, test := range []struct {
		name string
		edit func(*manifest)
	}{
		{"bad-unit", func(m *manifest) { m.Unit = "-invalid" }},
		{"duplicate", func(m *manifest) { m.Cases[1].ID = m.Cases[0].ID }},
		{"bad-last-case", func(m *manifest) { m.Cases[1].ID = "Case" }},
		{"missing-last-argv", func(m *manifest) { m.Cases[1].Candidate.Argv = []string{} }},
		{"negative-expected-exit", func(m *manifest) { m.Cases[1].ExpectedExitCode = new(-1) }},
		{"zero-timeout", func(m *manifest) { m.Cases[1].TimeoutMS = new(0) }},
		{"max-timeout", func(m *manifest) { m.Cases[1].TimeoutMS = new(maxTimeoutMS + 1) }},
		{"escaping-dir", func(m *manifest) { m.Cases[1].Candidate.Dir = "../" }},
		{"escaping-input", func(m *manifest) { m.Cases[1].Candidate.Inputs = []string{"../example"} }},
		{"escaping-executable", func(m *manifest) { m.Cases[1].Candidate.Argv[0] = "./../helper" }},
		{"absolute-input", func(m *manifest) { m.Cases[1].Candidate.Inputs = []string{filepath.Join(root, "outside")} }},
		{"absolute-executable", func(m *manifest) { m.Cases[1].Candidate.Argv[0] = filepath.Join(root, "outside") }},
		{"windows-absolute-executable", func(m *manifest) { m.Cases[1].Candidate.Argv[0] = "C:\\outside" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := fixtureSpec(command("controlled"), command("echo"))
			m.Cases = append(m.Cases, scenario{ID: "last", Baseline: command("quiet"), Candidate: command("quiet")})
			test.edit(&m)
			writeJSON(t, root, fixtureManifest, m)
			if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil {
				t.Fatal("invalid inactive scenario was accepted")
			}
			if _, err := os.Stat(filepath.Join(root, "runs")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ran a child for an invalid manifest, stat error = %v", err)
			}
		})
	}
	if _, err := Capture(t.Context(), root, filepath.Join(root, fixtureManifest), "baseline"); err == nil {
		t.Fatal("absolute manifest path was accepted")
	}
}

func TestSymlinkConfinement(t *testing.T) {
	root, command := fixture(t)
	outside := t.TempDir()
	writeFile(t, outside, "payload", []byte("external"), 0o600)
	if err := os.Symlink(outside, filepath.Join(root, "external")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}

	m := fixtureSpec(command("controlled"), command("quiet"))
	m.Cases[0].Candidate.Inputs = []string{"external/payload"}
	writeJSON(t, root, fixtureManifest, m)
	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil {
		t.Fatal("outside symlink input was accepted")
	}
	m.Cases[0].Candidate.Inputs = nil
	m.Cases[0].Candidate.Dir = "external"
	writeJSON(t, root, fixtureManifest, m)
	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil {
		t.Fatal("outside symlink directory was accepted")
	}
	m.Cases[0].Candidate.Dir = ""
	writeJSON(t, root, fixtureManifest, m)
	if err := os.Mkdir(filepath.Join(root, "alias"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("alias", filepath.Join(root, evidenceDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := Capture(t.Context(), root, fixtureManifest, "baseline"); err == nil {
		t.Fatal("internal evidence directory symlink was accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "runs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ran a child for an unsafe path, stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alias", m.Unit)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published a capture outside the evidence directory, stat error = %v", err)
	}
}

func TestInventory(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		"src/main.go", "src/main.py", "web/app.ts", "go.mod", "web/package.json",
		"src/data.txt", "node_modules/pkg/index.js", "vendor/other.go", "build/scratch.go",
		"target/debug/other.rs", ".git/objects/fake.go", ".anything-go/run/fake.go", ".go-anything/run/fake.go",
	} {
		writeFile(t, root, path, nil, 0o600)
	}
	if err := os.Symlink("src/main.go", filepath.Join(root, "other.go")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	path := strings.Repeat("d/", maxInventoryDepth+1) + "deep.go"
	writeFile(t, root, path, nil, 0o600)
	result, err := Inventory(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if result.Files != 6 || !result.Truncated ||
		!slices.Equal(result.Languages, []LanguageCount{{"Go", 1}, {"Python", 1}, {"TypeScript", 1}}) ||
		!slices.Equal(result.Markers, []ProjectMarker{{"go.mod", "Go"}, {"web/package.json", "JavaScript"}}) {
		t.Fatalf("unexpected inventory %#v", result)
	}
}

func fixtureSpec(baseline, candidate commandSpec) manifest {
	return manifest{Version: 1, Unit: "example", Cases: []scenario{{ID: "first", Baseline: baseline, Candidate: candidate}}}
}

func fixture(t *testing.T) (string, func(mode string) commandSpec) {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "helper" + filepath.Ext(executable)
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, name, data, 0o700)
	return root, func(mode string) commandSpec {
		return commandSpec{Argv: []string{"./" + name, "-test.run=^TestMigrationFixtureProcess$", "--", "go-anything-fixture", mode}}
	}
}

func capture(t *testing.T, root, side string) CaptureResult {
	t.Helper()
	result, err := Capture(t.Context(), root, fixtureManifest, side)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func compareError(t *testing.T, root, message string) {
	t.Helper()
	if _, err := Compare(t.Context(), root, fixtureManifest); err == nil || !strings.Contains(err.Error(), message) {
		t.Fatalf("expected comparison error mentioning %q, got %v", message, err)
	}
}

func writeJSON(t *testing.T, root, name string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, name, data, 0o600)
}

func writeFile(t *testing.T, root, name string, data []byte, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func symlink(t *testing.T, root, name, target string) {
	t.Helper()
	if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, name)); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symlink: %v", err)
		}
		t.Fatal(err)
	}
}

func TestMigrationFixtureProcess(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index == -1 || len(os.Args) != index+3 || os.Args[index+1] != "go-anything-fixture" {
		return
	}
	mode := os.Args[index+2]
	if mode == "controlled" {
		appendFixtureFile(t, "runs")
		control, _ := os.ReadFile("control")
		mode = string(control)
	}
	switch mode {
	case "echo":
		_, _ = os.Stdout.Write([]byte{0, 255, '\r', '\n'})
		_, _ = io.Copy(os.Stdout, os.Stdin)
		_, _ = os.Stderr.Write([]byte{254, 0, '\r', '\n'})
		os.Exit(7)
	case "different":
		_, _ = fmt.Fprint(os.Stdout, "different stdout")
		_, _ = fmt.Fprint(os.Stderr, "different stderr")
		os.Exit(8)
	case "unstable":
		data, _ := os.ReadFile("runs")
		_, _ = os.Stdout.Write(data)
	case "mutate-input":
		appendFixtureFile(t, "payload.txt")
	case "flood":
		_, _ = os.Stdout.Write(make([]byte, maxStreamBytes+1))
	case "stderr-flood":
		_, _ = os.Stderr.Write(make([]byte, maxStreamBytes+1))
	case "sleep":
		time.Sleep(2 * time.Second)
	case "signal":
		process, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := process.Kill(); err != nil {
			t.Fatal(err)
		}
	case "retained-output":
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.CommandContext(t.Context(), executable, "-test.run=^TestMigrationFixtureProcess$", "--", "go-anything-fixture", "sleep")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		os.Exit(9)
	case "", "quiet":
	default:
		t.Fatalf("unexpected helper mode %q", mode)
	}
	os.Exit(0)
}

func appendFixtureFile(t *testing.T, name string) {
	t.Helper()
	file, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("x")
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
}
