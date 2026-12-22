package migrate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	manifestVersion    = 1
	manifestVersionV2  = 2
	maxCases           = 64
	maxCasesV2         = 256
	maxManifestBytes   = 1 << 20
	maxInputFiles      = 256
	maxInputBytes      = 64 << 20
	maxInputTotalBytes = 256 << 20
	defaultTimeoutMS   = 5000
	maxTimeoutMS       = 60_000
	maxTimeoutMSV2     = 300_000
	maxStreamBytesV2   = 4 << 20
)

type manifest struct {
	Version        int           `json:"version"`
	Unit           string        `json:"unit"`
	MaxStreamBytes int           `json:"max_stream_bytes,omitzero"`
	Normalize      NormalizeSpec `json:"normalize,omitzero"`
	Cases          []scenario    `json:"cases"`
}

func (m manifest) streamLimit() int {
	if m.MaxStreamBytes > 0 {
		return m.MaxStreamBytes
	}
	return maxStreamBytes
}

type scenario struct {
	ID               string         `json:"id"`
	Stdin            string         `json:"stdin,omitempty"`
	StdinBase64      []byte         `json:"stdin_base64,omitempty"`
	TimeoutMS        *int           `json:"timeout_ms,omitempty"`
	ExpectedExitCode *int           `json:"expected_exit_code,omitempty"`
	Normalize        *NormalizeSpec `json:"normalize,omitempty"`
	Baseline         commandSpec    `json:"baseline"`
	Candidate        commandSpec    `json:"candidate"`
}

func (s scenario) stdinBytes() []byte {
	if s.StdinBase64 != nil {
		return s.StdinBase64
	}
	return []byte(s.Stdin)
}

func (s scenario) timeout() time.Duration {
	if s.TimeoutMS == nil {
		return defaultTimeoutMS * time.Millisecond
	}
	return time.Duration(*s.TimeoutMS) * time.Millisecond
}

func (s scenario) command(side string) commandSpec {
	if side == "baseline" {
		return s.Baseline
	}
	return s.Candidate
}

type commandSpec struct {
	Argv     []string          `json:"argv"`
	Dir      string            `json:"dir,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Inputs   []string          `json:"inputs,omitempty"`
	Setup    *commandSpec      `json:"setup,omitempty"`
	Teardown *commandSpec      `json:"teardown,omitempty"`

	explicitExecutable bool
}

var manifestMapFields = map[string]bool{
	"env": true,
}

func loadManifest(root *os.Root, name string) (manifest, string, error) {
	var m manifest
	data, err := readRegular(root, name, maxManifestBytes)
	if err != nil {
		return m, "", fmt.Errorf("manifest %q: %w", name, err)
	}
	if err := decodeStrictWithMaps(data, &m, manifestMapFields); err != nil {
		return m, "", fmt.Errorf("manifest %q: %w", name, err)
	}
	if m.Version != manifestVersion && m.Version != manifestVersionV2 {
		return m, "", fmt.Errorf("manifest version must be %d or %d", manifestVersion, manifestVersionV2)
	}
	if m.Version == manifestVersion {
		if m.MaxStreamBytes != 0 || !m.Normalize.isEmpty() {
			return m, "", errors.New("max_stream_bytes and normalize require manifest version 2")
		}
	}
	if m.MaxStreamBytes < 0 || m.MaxStreamBytes > maxStreamBytesV2 {
		return m, "", fmt.Errorf("max_stream_bytes must be between 1 and %d", maxStreamBytesV2)
	}
	if err := m.Normalize.validate(); err != nil {
		return m, "", err
	}
	if !validID(m.Unit) {
		return m, "", fmt.Errorf("invalid unit ID %q", m.Unit)
	}
	caseCap := maxCases
	timeoutCap := maxTimeoutMS
	if m.Version == manifestVersionV2 {
		caseCap = maxCasesV2
		timeoutCap = maxTimeoutMSV2
	}
	if len(m.Cases) == 0 || len(m.Cases) > caseCap {
		return m, "", fmt.Errorf("manifest must contain 1 to %d cases", caseCap)
	}

	seen := make(map[string]bool, len(m.Cases))
	for i := range m.Cases {
		s := &m.Cases[i]
		if !validID(s.ID) {
			return m, "", fmt.Errorf("invalid case ID %q", s.ID)
		}
		if seen[s.ID] {
			return m, "", fmt.Errorf("duplicate case ID %q", s.ID)
		}
		seen[s.ID] = true
		if s.Stdin != "" && s.StdinBase64 != nil {
			return m, "", fmt.Errorf("case %q: use only one of stdin and stdin_base64", s.ID)
		}
		if m.Version == manifestVersion && (s.StdinBase64 != nil || s.Normalize != nil) {
			return m, "", fmt.Errorf("case %q: stdin_base64 and normalize require manifest version 2", s.ID)
		}
		if s.Normalize != nil {
			if err := s.Normalize.validate(); err != nil {
				return m, "", fmt.Errorf("case %q: %w", s.ID, err)
			}
		}
		if s.TimeoutMS != nil && (*s.TimeoutMS < 1 || *s.TimeoutMS > timeoutCap) {
			return m, "", fmt.Errorf("case %q: timeout_ms must be between 1 and %d", s.ID, timeoutCap)
		}
		if s.ExpectedExitCode != nil && *s.ExpectedExitCode < 0 {
			return m, "", fmt.Errorf("case %q: expected_exit_code must be nonnegative", s.ID)
		}
		if err := s.Baseline.validate(root, m.Version, 0); err != nil {
			return m, "", fmt.Errorf("case %q baseline: %w", s.ID, err)
		}
		if err := s.Candidate.validate(root, m.Version, 0); err != nil {
			return m, "", fmt.Errorf("case %q candidate: %w", s.ID, err)
		}
	}
	return m, digest(data), nil
}

func (c *commandSpec) validate(root *os.Root, version, hookDepth int) error {
	if len(c.Argv) == 0 || c.Argv[0] == "" || c.Argv[0] == "." || c.Argv[0] == ".." {
		return errors.New("argv must start with an executable name or a local executable path")
	}
	for _, arg := range c.Argv {
		if strings.ContainsRune(arg, 0) {
			return errors.New("argv contains a NUL byte")
		}
	}
	if version == manifestVersion && (len(c.Env) > 0 || c.Setup != nil || c.Teardown != nil) {
		return errors.New("env, setup, and teardown require manifest version 2")
	}
	for k, v := range c.Env {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return fmt.Errorf("invalid env variable %q", k)
		}
	}
	if hookDepth > 0 && (c.Setup != nil || c.Teardown != nil) {
		return errors.New("setup/teardown hooks cannot declare nested hooks")
	}
	if c.Setup != nil {
		if err := c.Setup.validate(root, version, hookDepth+1); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
	}
	if c.Teardown != nil {
		if err := c.Teardown.validate(root, version, hookDepth+1); err != nil {
			return fmt.Errorf("teardown: %w", err)
		}
	}
	dir, err := localPath(cmp.Or(c.Dir, "."))
	if err != nil {
		return fmt.Errorf("dir: %w", err)
	}
	if err := validatePath(root, dir, true); err != nil {
		return fmt.Errorf("dir: %w", err)
	}
	c.Dir = dir

	exe := c.Argv[0]
	if pathIsAbsolute(exe) {
		return fmt.Errorf("executable %q must be relative", exe)
	}
	if strings.ContainsRune(exe, '/') || (runtime.GOOS == "windows" && strings.ContainsRune(exe, '\\')) {
		path := c.executablePath(dir)
		if _, err := localPath(path); err != nil {
			return fmt.Errorf("executable: %w", err)
		}
		if err := validatePath(root, path, false); err != nil {
			return fmt.Errorf("executable: %w", err)
		}
		c.explicitExecutable = true
	}

	for i, name := range c.Inputs {
		path, err := localPath(name)
		if err != nil {
			return fmt.Errorf("input: %w", err)
		}
		if err := validatePath(root, path, false); err != nil {
			return fmt.Errorf("input: %w", err)
		}
		c.Inputs[i] = path
	}
	return nil
}

func localPath(path string) (string, error) {
	if pathIsAbsolute(path) || !filepath.IsLocal(path) || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("path %q must stay within the project root", path)
	}
	return filepath.Clean(path), nil
}

func pathIsAbsolute(path string) bool {
	return filepath.IsAbs(path) || strings.HasPrefix(path, "\\") || hasDrivePrefix(path)
}

func hasDrivePrefix(path string) bool {
	return len(path) >= 2 && path[1] == ':' &&
		(('a' <= path[0] && path[0] <= 'z') || ('A' <= path[0] && path[0] <= 'Z'))
}

// A command on the other side may refer to a build product that does not exist yet.
func validatePath(root *os.Root, path string, directory bool) error {
	info, err := root.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return checkFileType(info, directory)
}

func checkFileType(info os.FileInfo, directory bool) error {
	if directory && !info.IsDir() {
		return fmt.Errorf("%q is not a directory", info.Name())
	}
	if !directory && !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", info.Name())
	}
	return nil
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i, c := range []byte(id) {
		if ('a' <= c && c <= 'z') || ('0' <= c && c <= '9') || (i > 0 && c == '-') {
			continue
		}
		return false
	}
	return true
}

func openProject(root string) (*os.Root, error) {
	path, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	info, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && opened.Mode().IsRegular() && os.SameFile(info, opened) {
		return file, nil
	}
	_ = file.Close()
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%q changed while being opened", name)
}

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func verifyManifest(root *os.Root, name, before string) error {
	data, err := readRegular(root, name, maxManifestBytes)
	if err != nil {
		return fmt.Errorf("re-read manifest: %w", err)
	}
	if digest(data) != before {
		return errors.New("manifest changed")
	}
	return nil
}

type fingerprint struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func (m manifest) projectPaths(root *os.Root, side string) ([]projectPaths, []string, error) {
	cases := make([]projectPaths, 0, len(m.Cases))
	items := make(map[string]struct{})
	for _, s := range m.Cases {
		command := s.command(side)
		paths, err := command.resolveProjectPaths(root)
		if err != nil {
			return nil, nil, fmt.Errorf("case %q %s: %w", s.ID, side, err)
		}
		cases = append(cases, paths)
		for _, path := range command.Inputs {
			items[path] = struct{}{}
		}
		if paths.Executable != "" {
			items[filepath.FromSlash(paths.Executable)] = struct{}{}
		}
	}
	if len(items) > maxInputFiles {
		return nil, nil, fmt.Errorf("%s declares more than %d input files", side, maxInputFiles)
	}
	return cases, slices.Sorted(maps.Keys(items)), nil
}

func takeSnapshot(ctx context.Context, root *os.Root, paths []string, budget int64) ([]fingerprint, error) {
	type fileFingerprint struct {
		info os.FileInfo
		sum  string
	}
	result := make([]fingerprint, 0, len(paths))
	resolvedPaths := make([]string, len(paths))
	files := make(map[string]fileFingerprint, len(paths))
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		canonical, info, err := resolvedPath(root, path, false)
		if err != nil {
			return nil, fmt.Errorf("input %q: %w", path, err)
		}
		resolvedPaths[i] = canonical
		entry, exists := files[canonical]
		if exists {
			if !os.SameFile(entry.info, info) {
				return nil, fmt.Errorf("input %q changed identity during snapshot", path)
			}
		} else {
			entry.info = info
			// Hard links can share one file identity under different canonical
			// paths. The number of inputs limits this scan to 512 entries.
			for _, existing := range files {
				if os.SameFile(existing.info, info) {
					entry.sum = existing.sum
					break
				}
			}
			if entry.sum == "" {
				sum, size, err := hashRegular(root, canonical, info, min(maxInputBytes, budget))
				if err != nil {
					return nil, fmt.Errorf("input %q: %w", path, err)
				}
				entry.sum = sum
				budget -= size
			}
			files[canonical] = entry
		}
		result = append(result, fingerprint{Path: filepath.ToSlash(path), SHA256: entry.sum})
	}
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		canonical, info, err := resolvedPath(root, path, false)
		if err != nil {
			return nil, fmt.Errorf("recheck input %q: %w", path, err)
		}
		if canonical != resolvedPaths[i] || !os.SameFile(files[canonical].info, info) {
			return nil, fmt.Errorf("input %q changed identity during snapshot", path)
		}
	}
	return result, nil
}

func hashRegular(root *os.Root, path string, expected os.FileInfo, limit int64) (string, int64, error) {
	file, err := openRegular(root, path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if !os.SameFile(expected, info) {
		return "", 0, errors.New("file changed identity before hashing")
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, limit+1))
	if err != nil {
		return "", 0, err
	}
	if size > limit {
		return "", 0, fmt.Errorf("file exceeds remaining input budget of %d bytes", limit)
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

// Decoder rejects unknown fields but accepts duplicate and case-folded keys.
// Check those separately and reject null so zero values cannot hide missing data.
func decodeStrict(data []byte, dst any) error {
	return decodeStrictWithMaps(data, dst, nil)
}

// decodeStrictWithMaps validates strict snake_case schema keys while permitting
// arbitrary valid UTF-8 map keys inside direct child objects named in mapFields
// (such as HTTP headers or environment variable maps).
func decodeStrictWithMaps(data []byte, dst any, mapFields map[string]bool) error {
	if !utf8.Valid(data) {
		return errors.New("JSON is not UTF-8")
	}
	tokens := json.NewDecoder(bytes.NewReader(data))
	tokens.UseNumber()
	if err := checkJSONValue(tokens, 0, false, mapFields); err != nil {
		return err
	}
	if _, err := tokens.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("unexpected JSON after the first value")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func checkJSONValue(decoder *json.Decoder, depth int, freeMapKeys bool, mapFields map[string]bool) error {
	if depth > 32 {
		return errors.New("JSON exceeds the nesting limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case nil:
		return errors.New("unexpected JSON null")
	case json.Delim('{'):
		seen := make(map[string]bool)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok || key == "" || strings.ContainsRune(key, 0) {
				return fmt.Errorf("invalid JSON field %q", key)
			}
			if !freeMapKeys && strings.ContainsFunc(key, func(c rune) bool {
				return c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9')
			}) {
				return fmt.Errorf("invalid JSON field %q", key)
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON field %q", key)
			}
			seen[key] = true
			childFree := mapFields != nil && mapFields[key]
			if err := checkJSONValue(decoder, depth+1, childFree, mapFields); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := checkJSONValue(decoder, depth+1, false, mapFields); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}
