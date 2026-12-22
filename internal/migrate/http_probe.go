package migrate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxProbeRequests      = 64
	defaultProbeBody      = maxStreamBytes / 2
	maxProbeBodyLimit     = 8 << 20
	defaultProbeTimeout   = 15 * time.Second
	maxProbeTimeout       = 120 * time.Second
	defaultReadyTimeoutMS = 10_000
	maxReadyTimeoutMS     = 60_000
)

// ProbeHTTPOptions allows CLI flags to configure probe-http v2 without modifying
// stdin JSON specs (for example --url, --port-env, --ready, --max-body).
type ProbeHTTPOptions struct {
	BaseURL        string
	PortEnv        string
	ReadyPath      string
	ReadyTimeoutMS int
	MaxBodyBytes   int
	HashOverBytes  int
}

type httpProbe struct {
	Server   *probeServerSpec `json:"server,omitempty"`
	Requests []probeRequest   `json:"requests"`
}

type probeServerSpec struct {
	Mode                string            `json:"mode,omitempty"` // port_stdout (default), port_env, port_arg, external
	BaseURL             string            `json:"base_url,omitempty"`
	PortEnv             string            `json:"port_env,omitempty"`
	ReadyPath           string            `json:"ready_path,omitempty"`
	ReadyStatus         int               `json:"ready_status,omitzero"`
	ReadyTimeoutMS      int               `json:"ready_timeout_ms,omitzero"`
	TimeoutMS           int               `json:"timeout_ms,omitzero"`
	MaxBodyBytes        int               `json:"max_body_bytes,omitzero"`
	HashLargeBodiesOver int               `json:"hash_large_bodies_over,omitzero"`
	Env                 map[string]string `json:"env,omitempty"`
}

type probeMultipartPart struct {
	Field         string `json:"field"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	Content       string `json:"content,omitempty"`
	ContentBase64 []byte `json:"content_base64,omitempty"`
}

type probeRequest struct {
	Name            string               `json:"name,omitempty"`
	Method          string               `json:"method,omitempty"`
	Path            string               `json:"path"`
	Headers         map[string]string    `json:"headers,omitempty"`
	Body            string               `json:"body,omitempty"`
	BodyBytes       []byte               `json:"body_base64,omitempty"`
	Form            map[string]string    `json:"form,omitempty"`
	Multipart       []probeMultipartPart `json:"multipart,omitempty"`
	ResponseHeaders []string             `json:"response_headers,omitempty"`
	Extract         map[string]string    `json:"extract,omitempty"`
}

type probeResponse struct {
	Status     int                 `json:"status"`
	Headers    map[string][]string `json:"headers,omitempty"`
	Body       []byte              `json:"body_base64,omitempty"`
	BodySHA256 string              `json:"body_sha256,omitempty"`
	BodyBytes  int                 `json:"body_bytes,omitzero"`
}

var httpProbeMapFields = map[string]bool{
	"headers": true,
	"env":     true,
	"form":    true,
	"extract": true,
}

// ProbeHTTP starts a local server (or targets an external loopback URL) and
// records responses for one ordered sequence of HTTP requests.
func ProbeHTTP(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return ProbeHTTPWithOptions(ctx, args, ProbeHTTPOptions{}, stdin, stdout, stderr)
}

// ProbeHTTPWithOptions supports both v1 stdout-port servers and v2 standard
// servers (PORT/SERVER_PORT env injection, {port} argv replacement, HTTP
// readiness polling like Laravel Go's /up, external URLs, response variable
// bindings, multipart uploads, and large-asset hashing).
func ProbeHTTPWithOptions(ctx context.Context, args []string, opts ProbeHTTPOptions, stdin io.Reader, stdout, stderr io.Writer) error {
	var spec httpProbe
	data, err := io.ReadAll(io.LimitReader(stdin, maxManifestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifestBytes {
		return errors.New("HTTP spec exceeds 1 MiB")
	}
	if err := decodeStrictWithMaps(data, &spec, httpProbeMapFields); err != nil {
		return fmt.Errorf("HTTP spec: %w", err)
	}
	if len(spec.Requests) == 0 || len(spec.Requests) > maxProbeRequests {
		return fmt.Errorf("HTTP spec must contain 1 to %d requests", maxProbeRequests)
	}

	srv := mergeProbeServerSpec(spec.Server, opts)
	mode, err := resolveProbeMode(srv, args)
	if err != nil {
		return err
	}
	if mode != "external" && len(args) == 0 {
		return errors.New("expected a local server command after --")
	}

	// Validate static request syntax before launching any server process.
	for i, request := range spec.Requests {
		if err := validateProbeRequestStatic(request); err != nil {
			return fmt.Errorf("request %d: %w", i+1, err)
		}
	}

	timeout := defaultProbeTimeout
	if srv.TimeoutMS > 0 {
		if srv.TimeoutMS > int(maxProbeTimeout/time.Millisecond) {
			return fmt.Errorf("server.timeout_ms exceeds %d", maxProbeTimeout/time.Millisecond)
		}
		timeout = time.Duration(srv.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var base string
	var cleanup func()
	var srvStderr *boundedBuffer
	if mode == "external" {
		parsed, err := validateLoopbackBaseURL(srv.BaseURL)
		if err != nil {
			return err
		}
		base = parsed
	} else {
		var err error
		srvStderr = &boundedBuffer{limit: 16 << 10}
		base, cleanup, err = startProbeServer(ctx, mode, srv, args, srvStderr)
		if err != nil {
			if srvStderr.Len() > 0 {
				_, _ = stderr.Write(srvStderr.Bytes())
			}
			return err
		}
		defer cleanup()
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	maxBody := cmp.Or(srv.MaxBodyBytes, defaultProbeBody)
	if maxBody < 1 || maxBody > maxProbeBodyLimit {
		return fmt.Errorf("max_body_bytes must be between 1 and %d", maxProbeBodyLimit)
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		DisableCompression:     true,
		MaxResponseHeaderBytes: int64(max(defaultProbeBody, maxBody)),
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	if mode != "port_stdout" {
		if err := waitForProbeServer(ctx, client, base, srv); err != nil {
			if srvStderr != nil && srvStderr.Len() > 0 {
				_, _ = stderr.Write(srvStderr.Bytes())
			}
			return err
		}
	}

	vars := make(map[string]string)
	responses := make([]probeResponse, 0, len(spec.Requests))
	remaining := maxBody
	for i, request := range spec.Requests {
		resolved, err := request.expandVars(vars)
		if err != nil {
			return fmt.Errorf("request %d: %w", i+1, err)
		}
		obs, rawBody, respHeaders, respCookies, err := resolved.observe(ctx, client, base, remaining, srv.HashLargeBodiesOver)
		if err != nil {
			if srvStderr != nil && srvStderr.Len() > 0 {
				_, _ = stderr.Write(srvStderr.Bytes())
			}
			return fmt.Errorf("request %d: %w", i+1, err)
		}
		remaining -= len(obs.Body)
		if len(request.Extract) > 0 {
			if err := extractResponseVars(request.Extract, rawBody, respHeaders, respCookies, vars); err != nil {
				return fmt.Errorf("request %d extract: %w", i+1, err)
			}
		}
		responses = append(responses, obs)
	}

	output, err := json.Marshal(responses)
	if err != nil {
		return err
	}
	streamCap := maxStreamBytes
	if srv.MaxBodyBytes > defaultProbeBody || srv.HashLargeBodiesOver > 0 {
		streamCap = maxStreamBytesV2
	}
	if len(output)+1 > streamCap {
		return errors.New("HTTP response observations exceed the capture stream limit")
	}
	_, err = fmt.Fprintln(stdout, string(output))
	return err
}

func mergeProbeServerSpec(spec *probeServerSpec, opts ProbeHTTPOptions) probeServerSpec {
	var out probeServerSpec
	if spec != nil {
		out = *spec
	}
	if opts.BaseURL != "" {
		out.BaseURL = opts.BaseURL
		if out.Mode == "" {
			out.Mode = "external"
		}
	}
	if opts.PortEnv != "" {
		out.PortEnv = opts.PortEnv
		if out.Mode == "" {
			out.Mode = "port_env"
		}
	}
	if opts.ReadyPath != "" {
		out.ReadyPath = opts.ReadyPath
		if out.Mode == "" {
			out.Mode = "port_env"
		}
	}
	if opts.ReadyTimeoutMS > 0 {
		out.ReadyTimeoutMS = opts.ReadyTimeoutMS
	}
	if opts.MaxBodyBytes > 0 {
		out.MaxBodyBytes = opts.MaxBodyBytes
	}
	if opts.HashOverBytes > 0 {
		out.HashLargeBodiesOver = opts.HashOverBytes
	}
	return out
}

func resolveProbeMode(srv probeServerSpec, args []string) (string, error) {
	if srv.Mode != "" {
		switch srv.Mode {
		case "port_stdout", "port_env", "port_arg", "external":
			return srv.Mode, nil
		default:
			return "", fmt.Errorf("unknown server mode %q (expected port_stdout, port_env, port_arg, or external)", srv.Mode)
		}
	}
	if srv.BaseURL != "" {
		return "external", nil
	}
	for _, a := range args {
		if strings.Contains(a, "{port}") {
			return "port_arg", nil
		}
	}
	if srv.PortEnv != "" || srv.ReadyPath != "" {
		return "port_env", nil
	}
	return "port_stdout", nil
}

func validateLoopbackBaseURL(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fmt.Errorf("invalid base_url %q", raw)
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return "", fmt.Errorf("base_url %q must target loopback (127.0.0.1, localhost, or ::1)", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

func allocateFreeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func startProbeServer(ctx context.Context, mode string, srv probeServerSpec, args []string, stderr io.Writer) (string, func(), error) {
	cmdArgs := slices.Clone(args)
	envOverrides := make(map[string]string, len(srv.Env)+4)
	maps.Copy(envOverrides, srv.Env)

	var assignedPort int
	if mode == "port_env" || mode == "port_arg" {
		port, err := allocateFreeLoopbackPort()
		if err != nil {
			return "", nil, fmt.Errorf("allocate ephemeral port: %w", err)
		}
		assignedPort = port
		portStr := strconv.Itoa(port)
		if mode == "port_arg" {
			for i := range cmdArgs {
				cmdArgs[i] = strings.ReplaceAll(cmdArgs[i], "{port}", portStr)
			}
		} else {
			envOverrides["PORT"] = portStr
			envOverrides["SERVER_HOST"] = "127.0.0.1"
			envOverrides["SERVER_PORT"] = portStr
			if srv.PortEnv != "" {
				envOverrides[srv.PortEnv] = portStr
			}
		}
	}

	cmdCtx, cancelCmd := context.WithCancel(ctx)
	cmd := exec.CommandContext(cmdCtx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Env = mergedEnv(envOverrides)
	cmd.Stderr = stderr
	cmd.WaitDelay = 250 * time.Millisecond
	configureProcessGroup(cmd)

	var line *portLine
	if mode == "port_stdout" {
		line = &portLine{result: make(chan int, 1)}
		cmd.Stdout = line
	} else {
		cmd.Stdout = io.Discard
	}

	if err := cmd.Start(); err != nil {
		cancelCmd()
		return "", nil, fmt.Errorf("start HTTP server: %w", err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	cleanup := func() {
		cancelCmd()
		<-done
	}

	if mode == "port_stdout" {
		select {
		case <-ctx.Done():
			cleanup()
			return "", nil, fmt.Errorf("wait for HTTP server port: %w", ctx.Err())
		case <-done:
			cancelCmd()
			if waitErr != nil {
				return "", nil, fmt.Errorf("HTTP server exited before reporting its port: %w", waitErr)
			}
			return "", nil, errors.New("HTTP server exited before it could serve requests")
		case port := <-line.result:
			if port < 1 || port > 65535 {
				cleanup()
				return "", nil, errors.New("HTTP server must print a numeric port on the first line of stdout")
			}
			assignedPort = port
		}
	}

	return "http://127.0.0.1:" + strconv.Itoa(assignedPort), cleanup, nil
}

func waitForProbeServer(ctx context.Context, client *http.Client, base string, srv probeServerSpec) error {
	readyTimeout := defaultReadyTimeoutMS * time.Millisecond
	if srv.ReadyTimeoutMS > 0 {
		if srv.ReadyTimeoutMS > maxReadyTimeoutMS {
			return fmt.Errorf("ready_timeout_ms must be <= %d", maxReadyTimeoutMS)
		}
		readyTimeout = time.Duration(srv.ReadyTimeoutMS) * time.Millisecond
	}
	readyCtx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()

	parsed, err := url.Parse(base)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		if srv.ReadyPath != "" {
			req, err := http.NewRequestWithContext(readyCtx, http.MethodGet, base+srv.ReadyPath, nil)
			if err != nil {
				return err
			}
			resp, err := client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if srv.ReadyStatus > 0 {
					if resp.StatusCode == srv.ReadyStatus {
						return nil
					}
				} else if resp.StatusCode >= 200 && resp.StatusCode < 500 {
					return nil
				}
			}
		} else {
			conn, err := net.DialTimeout("tcp", parsed.Host, 150*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				return nil
			}
		}

		select {
		case <-readyCtx.Done():
			return fmt.Errorf("HTTP server not ready at %s%s: %w", base, srv.ReadyPath, readyCtx.Err())
		case <-ticker.C:
		}
	}
}

var varPlaceholderRE = regexp.MustCompile(`\{\{([a-zA-Z0-9_.-]+)\}\}`)

func validateProbeRequestStatic(p probeRequest) error {
	// Substitute dummy values for {{var}} when checking path syntax.
	samplePath := varPlaceholderRE.ReplaceAllString(p.Path, "placeholder")
	parsed, err := url.ParseRequestURI(samplePath)
	if err != nil || !strings.HasPrefix(samplePath, "/") || strings.HasPrefix(samplePath, "//") || parsed.IsAbs() ||
		strings.ContainsAny(samplePath, "\\#") {
		return errors.New("path must be a path on the loopback server")
	}
	bodyModes := 0
	if p.Body != "" {
		bodyModes++
	}
	if p.BodyBytes != nil {
		bodyModes++
	}
	if len(p.Form) > 0 {
		bodyModes++
	}
	if len(p.Multipart) > 0 {
		bodyModes++
	}
	if bodyModes > 1 {
		return errors.New("use only one of body, body_base64, form, and multipart")
	}
	if _, err := p.httpRequest(context.Background(), "http://127.0.0.1:1"); err != nil {
		return err
	}
	return nil
}

func (p probeRequest) expandVars(vars map[string]string) (probeRequest, error) {
	if len(vars) == 0 {
		return p, nil
	}
	expand := func(s string) (string, error) {
		var missing string
		out := varPlaceholderRE.ReplaceAllStringFunc(s, func(match string) string {
			key := match[2 : len(match)-2]
			if val, ok := vars[key]; ok {
				return val
			}
			missing = key
			return match
		})
		if missing != "" {
			return "", fmt.Errorf("unknown response binding variable %q", missing)
		}
		return out, nil
	}

	out := p
	var err error
	if out.Path, err = expand(p.Path); err != nil {
		return out, err
	}
	if out.Body, err = expand(p.Body); err != nil {
		return out, err
	}
	if len(p.Headers) > 0 {
		out.Headers = make(map[string]string, len(p.Headers))
		for k, v := range p.Headers {
			ev, err := expand(v)
			if err != nil {
				return out, err
			}
			out.Headers[k] = ev
		}
	}
	if len(p.Form) > 0 {
		out.Form = make(map[string]string, len(p.Form))
		for k, v := range p.Form {
			ev, err := expand(v)
			if err != nil {
				return out, err
			}
			out.Form[k] = ev
		}
	}
	if len(p.Multipart) > 0 {
		out.Multipart = slices.Clone(p.Multipart)
		for i, part := range out.Multipart {
			if part.Content != "" {
				ev, err := expand(part.Content)
				if err != nil {
					return out, err
				}
				out.Multipart[i].Content = ev
			}
		}
	}
	return out, nil
}

func (p probeRequest) httpRequest(ctx context.Context, base string) (*http.Request, error) {
	var bodyReader io.Reader
	var autoContentType string
	switch {
	case p.BodyBytes != nil:
		bodyReader = bytes.NewReader(p.BodyBytes)
	case len(p.Form) > 0:
		vals := url.Values{}
		for _, k := range slices.Sorted(maps.Keys(p.Form)) {
			vals.Set(k, p.Form[k])
		}
		bodyReader = strings.NewReader(vals.Encode())
		autoContentType = "application/x-www-form-urlencoded"
	case len(p.Multipart) > 0:
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		_ = writer.SetBoundary("goanythingboundary0123456789")
		for _, part := range p.Multipart {
			if part.Field == "" {
				return nil, errors.New("multipart field name is required")
			}
			var partWriter io.Writer
			var err error
			if part.Filename != "" {
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, part.Field, part.Filename))
				h.Set("Content-Type", cmp.Or(part.ContentType, "application/octet-stream"))
				partWriter, err = writer.CreatePart(h)
			} else {
				partWriter, err = writer.CreateFormField(part.Field)
			}
			if err != nil {
				return nil, err
			}
			payload := part.ContentBase64
			if payload == nil {
				payload = []byte(part.Content)
			}
			if _, err := partWriter.Write(payload); err != nil {
				return nil, err
			}
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(buf.Bytes())
		autoContentType = writer.FormDataContentType()
	default:
		bodyReader = bytes.NewReader([]byte(p.Body))
	}

	request, err := http.NewRequestWithContext(ctx, p.Method, base+p.Path, bodyReader)
	if err != nil {
		return nil, err
	}
	seenHeaders := make(map[string]bool, len(p.Headers))
	for name, value := range p.Headers {
		if !validHTTPHeaderName(name) {
			return nil, fmt.Errorf("invalid HTTP header name %q", name)
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("invalid HTTP header value for %q", name)
		}
		canon := http.CanonicalHeaderKey(name)
		if seenHeaders[canon] {
			return nil, fmt.Errorf("duplicate HTTP header %q", name)
		}
		seenHeaders[canon] = true
		request.Header.Set(name, value)
	}
	if autoContentType != "" && !seenHeaders["Content-Type"] {
		request.Header.Set("Content-Type", autoContentType)
	}
	if !seenHeaders["Accept-Encoding"] {
		request.Header.Set("Accept-Encoding", "identity")
	}
	return request, nil
}

func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func (p probeRequest) observe(ctx context.Context, client *http.Client, base string, remaining, hashOver int) (probeResponse, []byte, http.Header, []*http.Cookie, error) {
	request, err := p.httpRequest(ctx, base)
	if err != nil {
		return probeResponse{}, nil, nil, nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return probeResponse{}, nil, nil, nil, err
	}
	defer response.Body.Close()

	readCap := remaining
	if hashOver > 0 && maxProbeBodyLimit > readCap {
		readCap = maxProbeBodyLimit
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(readCap)+1))
	if err != nil {
		return probeResponse{}, nil, nil, nil, err
	}
	if len(body) > readCap {
		return probeResponse{}, nil, nil, nil, fmt.Errorf("HTTP response bodies exceed %d bytes per sequence", readCap)
	}

	result := probeResponse{Status: response.StatusCode}
	if hashOver > 0 && len(body) > hashOver {
		result.BodySHA256 = digest(body)
		result.BodyBytes = len(body)
	} else {
		if len(body) > remaining {
			return probeResponse{}, nil, nil, nil, fmt.Errorf("HTTP response bodies exceed %d bytes per sequence", remaining)
		}
		// Keep empty slice non-nil so v1 marshals "body_base64": "" identically when hashOver==0.
		if body == nil {
			body = []byte{}
		}
		result.Body = body
	}

	if len(p.ResponseHeaders) > 0 {
		result.Headers = make(map[string][]string, len(p.ResponseHeaders))
		for _, name := range p.ResponseHeaders {
			result.Headers[http.CanonicalHeaderKey(name)] = response.Header.Values(name)
		}
	}
	return result, body, response.Header, response.Cookies(), nil
}

func extractResponseVars(rules map[string]string, body []byte, headers http.Header, cookies []*http.Cookie, vars map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(rules)) {
		expr := rules[key]
		kind, spec, ok := strings.Cut(expr, ":")
		if !ok {
			return fmt.Errorf("binding %q must use json:, header:, cookie:, or regex: prefix", key)
		}
		switch kind {
		case "header":
			val := headers.Get(spec)
			if val == "" {
				return fmt.Errorf("binding %q: header %q not found", key, spec)
			}
			vars[key] = val
		case "cookie":
			found := false
			for _, c := range cookies {
				if c.Name == spec {
					vars[key] = c.Value
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("binding %q: cookie %q not found", key, spec)
			}
		case "regex":
			re, err := regexp.Compile(spec)
			if err != nil {
				return fmt.Errorf("binding %q regex: %w", key, err)
			}
			m := re.FindSubmatch(body)
			if len(m) < 2 {
				return fmt.Errorf("binding %q: regex %q had no capture match", key, spec)
			}
			vars[key] = string(m[1])
		case "json":
			val, err := extractJSONPathValue(body, spec)
			if err != nil {
				return fmt.Errorf("binding %q: %w", key, err)
			}
			vars[key] = val
		default:
			return fmt.Errorf("binding %q: unsupported extractor %q", key, kind)
		}
	}
	return nil
}

func extractJSONPathValue(body []byte, path string) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var current any
	if err := dec.Decode(&current); err != nil {
		return "", fmt.Errorf("decode JSON: %w", err)
	}
	trimmed := strings.TrimPrefix(path, "$")
	trimmed = strings.TrimPrefix(trimmed, ".")
	if trimmed == "" {
		return stringifyJSONScalar(current)
	}
	for seg := range strings.SplitSeq(trimmed, ".") {
		if name, rest, hasBracket := strings.Cut(seg, "["); hasBracket {
			if name != "" {
				m, ok := current.(map[string]any)
				if !ok {
					return "", fmt.Errorf("path %q: expected object at %q", path, name)
				}
				current, ok = m[name]
				if !ok {
					return "", fmt.Errorf("path %q: missing key %q", path, name)
				}
			}
			idxStr := strings.TrimSuffix(rest, "]")
			idx, err := strconv.Atoi(idxStr)
			if err != nil {
				return "", fmt.Errorf("path %q: invalid index %q", path, idxStr)
			}
			arr, ok := current.([]any)
			if !ok || idx < 0 || idx >= len(arr) {
				return "", fmt.Errorf("path %q: index %d out of bounds", path, idx)
			}
			current = arr[idx]
			continue
		}
		m, ok := current.(map[string]any)
		if !ok {
			return "", fmt.Errorf("path %q: expected object at %q", path, seg)
		}
		current, ok = m[seg]
		if !ok {
			return "", fmt.Errorf("path %q: missing key %q", path, seg)
		}
	}
	return stringifyJSONScalar(current)
}

func stringifyJSONScalar(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case json.Number:
		return x.String(), nil
	case bool:
		return strconv.FormatBool(x), nil
	case []byte:
		return base64.StdEncoding.EncodeToString(x), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
}

// portLine reads the handshake and drains subsequent logging without buffering it.
type portLine struct {
	buf    []byte
	result chan int
	sent   bool
}

func (p *portLine) Write(chunk []byte) (int, error) {
	if p.sent {
		return len(chunk), nil
	}
	line, _, complete := bytes.Cut(chunk, []byte{'\n'})
	const maxLine = 16
	if len(p.buf)+len(line) > maxLine {
		p.sent = true
		p.result <- 0
		return len(chunk), nil
	}
	p.buf = append(p.buf, line...)
	if complete {
		port, _ := strconv.Atoi(strings.TrimSuffix(string(p.buf), "\r"))
		p.sent = true
		p.result <- port
	}
	return len(chunk), nil
}

type boundedBuffer struct {
	limit int
	buf   bytes.Buffer
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if rem := b.limit - b.buf.Len(); rem > 0 {
		if len(p) <= rem {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) Len() int      { return b.buf.Len() }
func (b *boundedBuffer) Bytes() []byte { return b.buf.Bytes() }
