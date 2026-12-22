package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	maxProbeRequests = 24
	maxProbeBody     = maxStreamBytes / 2
	probeTimeout     = 15 * time.Second
)

type httpProbe struct {
	Requests []probeRequest `json:"requests"`
}

type probeRequest struct {
	Method          string            `json:"method,omitempty"`
	Path            string            `json:"path"`
	Headers         map[string]string `json:"headers,omitempty"`
	Body            string            `json:"body,omitempty"`
	BodyBytes       []byte            `json:"body_base64,omitempty"`
	ResponseHeaders []string          `json:"response_headers,omitempty"`
}

type probeResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    []byte              `json:"body_base64"`
}

// ProbeHTTP starts a local server and records responses for one sequence of requests.
// The server reports its ephemeral port on the first line of stdout.
func ProbeHTTP(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected a local server command after --")
	}
	var spec httpProbe
	data, err := io.ReadAll(io.LimitReader(stdin, maxManifestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifestBytes {
		return errors.New("HTTP spec exceeds 1 MiB")
	}
	if err := decodeStrictWithMaps(data, &spec, map[string]bool{"headers": true}); err != nil {
		return fmt.Errorf("HTTP spec: %w", err)
	}
	if len(spec.Requests) == 0 || len(spec.Requests) > maxProbeRequests {
		return fmt.Errorf("HTTP spec must contain 1 to %d requests", maxProbeRequests)
	}
	for i, request := range spec.Requests {
		path, err := url.ParseRequestURI(request.Path)
		if err != nil || !strings.HasPrefix(request.Path, "/") || strings.HasPrefix(request.Path, "//") || path.IsAbs() ||
			strings.ContainsAny(request.Path, "\\#") {
			return fmt.Errorf("request %d path must be a path on the loopback server", i+1)
		}
		// Validate request syntax before launching a server.
		if _, err := request.httpRequest(ctx, "http://127.0.0.1:1"); err != nil {
			return fmt.Errorf("request %d: %w", i+1, err)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	line := &portLine{result: make(chan int, 1)}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = line, stderr
	cmd.WaitDelay = 250 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start HTTP server: %w", err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	var port int
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for HTTP server port: %w", ctx.Err())
	case <-done:
		if waitErr != nil {
			return fmt.Errorf("HTTP server exited before reporting its port: %w", waitErr)
		}
		return errors.New("HTTP server exited before it could serve requests")
	case port = <-line.result:
		if port < 1 || port > 65535 {
			return errors.New("HTTP server must print a numeric port on the first line of stdout")
		}
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxProbeBody,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	responses := make([]probeResponse, 0, len(spec.Requests))
	remaining := maxProbeBody
	for i, request := range spec.Requests {
		observation, err := request.observe(ctx, client, base, remaining)
		if err != nil {
			return fmt.Errorf("request %d: %w", i+1, err)
		}
		remaining -= len(observation.Body)
		responses = append(responses, observation)
	}
	output, err := json.Marshal(responses)
	if err != nil {
		return err
	}
	if len(output)+1 > maxStreamBytes {
		return errors.New("HTTP response observations exceed the capture stream limit")
	}
	_, err = fmt.Fprintln(stdout, string(output))
	return err
}

func (p probeRequest) httpRequest(ctx context.Context, base string) (*http.Request, error) {
	if p.Body != "" && p.BodyBytes != nil {
		return nil, errors.New("use only one of body and body_base64")
	}
	body := bytes.NewReader(p.BodyBytes)
	if p.BodyBytes == nil {
		body = bytes.NewReader([]byte(p.Body))
	}
	request, err := http.NewRequestWithContext(ctx, p.Method, base+p.Path, body)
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

func (p probeRequest) observe(ctx context.Context, client *http.Client, base string, remaining int) (probeResponse, error) {
	request, err := p.httpRequest(ctx, base)
	if err != nil {
		return probeResponse{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return probeResponse{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(remaining)+1))
	if err != nil {
		return probeResponse{}, err
	}
	if len(body) > remaining {
		return probeResponse{}, errors.New("HTTP response bodies exceed 32 KiB per sequence")
	}
	result := probeResponse{Status: response.StatusCode, Body: body}
	if len(p.ResponseHeaders) > 0 {
		result.Headers = make(map[string][]string, len(p.ResponseHeaders))
		for _, name := range p.ResponseHeaders {
			result.Headers[http.CanonicalHeaderKey(name)] = response.Header.Values(name)
		}
	}
	return result, nil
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
