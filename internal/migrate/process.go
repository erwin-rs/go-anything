package migrate

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxStreamBytes = 64 << 10

type observation struct {
	stdout   []byte
	stderr   []byte
	exitCode int
}

type projectPaths struct {
	Dir        string `json:"resolved_dir"`
	Executable string `json:"resolved_executable,omitempty"`
}

func (c commandSpec) executablePath(dir string) string {
	// Keep any parent components until symlinks have been resolved.
	return dir + string(filepath.Separator) + c.Argv[0]
}

func (c commandSpec) resolveProjectPaths(root *os.Root) (projectPaths, error) {
	dir, _, err := resolvedPath(root, c.Dir, true)
	if err != nil {
		return projectPaths{}, fmt.Errorf("dir: %w", err)
	}
	paths := projectPaths{Dir: filepath.ToSlash(dir)}
	if c.explicitExecutable {
		executable, _, err := resolvedPath(root, c.executablePath(dir), false)
		if err != nil {
			return projectPaths{}, fmt.Errorf("executable: %w", err)
		}
		paths.Executable = filepath.ToSlash(executable)
	}
	return paths, nil
}

func (c commandSpec) launchExecutable(root *os.Root, paths projectPaths) (string, error) {
	if !c.explicitExecutable {
		path, err := exec.LookPath(c.Argv[0])
		if err != nil {
			return "", err
		}
		// A relative PATH entry is resolved against the caller's working
		// directory, which can differ from the scenario's Cmd.Dir.
		return filepath.Abs(path)
	}
	if runtime.GOOS != "windows" {
		// The executable spelling is observable as $0 in interpreter scripts.
		return c.Argv[0], nil
	}
	executable := filepath.Join(root.Name(), filepath.FromSlash(paths.Executable))
	// Go's Windows launcher can append PATHEXT suffixes invisibly. If the
	// exact path already has a recognized suffix, it passes the path directly.
	if !windowsExecutableSuffix(c.Argv[0]) || !windowsExecutableSuffix(executable) {
		return "", errors.New("explicit Windows executable and its target must have a PATHEXT suffix")
	}
	return executable, nil
}

func windowsExecutableSuffix(path string) bool {
	ext := filepath.Ext(path)
	for suffix := range strings.SplitSeq(cmp.Or(os.Getenv("PATHEXT"), ".COM;.EXE;.BAT;.CMD"), ";") {
		if suffix != "" && strings.EqualFold(ext, "."+strings.TrimPrefix(suffix, ".")) {
			return true
		}
	}
	return false
}

func (c commandSpec) verifyPaths(root *os.Root, expected projectPaths) error {
	paths, err := c.resolveProjectPaths(root)
	if err != nil {
		return err
	}
	return expected.check(paths)
}

func (p projectPaths) check(current projectPaths) error {
	if p.Dir != current.Dir {
		return errors.New("resolved working directory changed")
	}
	if p.Executable != current.Executable {
		return errors.New("resolved local executable changed")
	}
	return nil
}

func resolvedPath(root *os.Root, name string, directory bool) (string, os.FileInfo, error) {
	info, err := root.Stat(name)
	if err != nil {
		return "", nil, err
	}
	if err := checkFileType(info, directory); err != nil {
		return "", nil, err
	}
	path, err := filepath.EvalSymlinks(root.Name() + string(filepath.Separator) + name)
	if err != nil {
		return "", nil, err
	}
	relative, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(relative) {
		return "", nil, fmt.Errorf("path %q resolves outside the project root", name)
	}
	resolved, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if !os.SameFile(info, resolved) {
		return "", nil, fmt.Errorf("path %q changed while being resolved", name)
	}
	return relative, info, nil
}

func runHook(ctx context.Context, root *os.Root, hook *commandSpec, timeout time.Duration) error {
	if hook == nil {
		return nil
	}
	paths, err := hook.resolveProjectPaths(root)
	if err != nil {
		return err
	}
	executable, err := hook.launchExecutable(root, paths)
	if err != nil {
		return err
	}
	deadline, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	cmd := exec.CommandContext(deadline, executable, hook.Argv[1:]...)
	cmd.Args[0] = hook.Argv[0]
	cmd.Dir = filepath.Join(root.Name(), filepath.FromSlash(paths.Dir))
	cmd.Env = mergedEnv(hook.Env)
	cmd.WaitDelay = 250 * time.Millisecond
	configureProcessGroup(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, truncateStr(strings.TrimSpace(string(out)), 240))
	}
	return nil
}

func mergedEnv(overrides map[string]string) []string {
	if len(overrides) == 0 {
		return nil
	}
	base := os.Environ()
	index := make(map[string]int, len(base))
	for i, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok {
			index[k] = i
		}
	}
	out := slices.Clone(base)
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		entry := k + "=" + overrides[k]
		if pos, exists := index[k]; exists {
			out[pos] = entry
		} else {
			index[k] = len(out)
			out = append(out, entry)
		}
	}
	return out
}

func observe(ctx context.Context, root *os.Root, input scenario, side string, paths projectPaths, executable string, streamLimit int) (observation, error) {
	var result observation
	spec := input.command(side)
	if err := spec.verifyPaths(root, paths); err != nil {
		return result, err
	}
	if err := runHook(ctx, root, spec.Setup, input.timeout()); err != nil {
		return result, fmt.Errorf("setup hook: %w", err)
	}
	var teardownErr error
	defer func() {
		if spec.Teardown != nil {
			teardownErr = runHook(ctx, root, spec.Teardown, input.timeout())
		}
	}()

	deadline, stop := context.WithTimeout(ctx, input.timeout())
	defer stop()
	runCtx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	cmd := exec.CommandContext(runCtx, executable, spec.Argv[1:]...)
	cmd.Args[0] = spec.Argv[0]
	cmd.Dir = filepath.Join(root.Name(), filepath.FromSlash(paths.Dir))
	cmd.Env = mergedEnv(spec.Env)
	cmd.Stdin = bytes.NewReader(input.stdinBytes())
	cmd.WaitDelay = 250 * time.Millisecond
	configureProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, err
	}
	defer stdout.Close()
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return result, err
	}
	defer stderr.Close()
	if err := cmd.Start(); err != nil {
		if cause := context.Cause(runCtx); cause != nil {
			return result, cause
		}
		return result, fmt.Errorf("launch: %w", err)
	}

	// Own the output reads so a descendant holding a pipe open cannot turn an
	// incomplete stream into a valid observation, even for a nonzero exit.
	stopClosing := context.AfterFunc(runCtx, func() {
		_ = stdout.Close()
		_ = stderr.Close()
	})
	defer stopClosing()
	var readers sync.WaitGroup
	readers.Go(func() { result.stdout = readStream(stdout, "stdout", streamLimit, cancel) })
	readers.Go(func() { result.stderr = readStream(stderr, "stderr", streamLimit, cancel) })
	readers.Wait()
	err = cmd.Wait()
	if spec.Teardown != nil {
		if tErr := runHook(ctx, root, spec.Teardown, input.timeout()); tErr != nil && err == nil {
			return result, fmt.Errorf("teardown hook: %w", tErr)
		}
		spec.Teardown = nil
	}
	_ = teardownErr
	if cause := context.Cause(runCtx); cause != nil {
		return result, cause
	}
	if err == nil {
		return result, nil
	}
	if exited, ok := errors.AsType[*exec.ExitError](err); ok && exited.ExitCode() >= 0 {
		result.exitCode = exited.ExitCode()
		return result, nil
	}
	return result, fmt.Errorf("process: %w", err)
}

func readStream(reader io.Reader, name string, limit int, cancel context.CancelCauseFunc) []byte {
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		cancel(fmt.Errorf("read %s: %w", name, err))
	} else if len(data) > limit {
		cancel(fmt.Errorf("%s exceeds %d bytes", name, limit))
	}
	return data
}
