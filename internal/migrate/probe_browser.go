package migrate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// BrowserProbeSpec defines a declarative browser parity check for frontends
// (React/Next/Vue/Inertia v3/HTML views). It captures rendered title, SEO/head
// meta tags, canonical link, normalized DOM text, and HTTP status using a real
// headless Chromium/Chrome binary (with optional server auto-start).
type BrowserProbeSpec struct {
	Server    *probeServerSpec `json:"server,omitempty"`
	Pages     []BrowserPageReq `json:"pages"`
	Normalize NormalizeSpec    `json:"normalize,omitzero"`
}

// BrowserPageReq specifies one page path to render in a headless browser.
type BrowserPageReq struct {
	Path      string `json:"path"`
	WaitMS    int    `json:"wait_ms,omitzero"`
	CheckText string `json:"check_text,omitempty"`
}

// BrowserPageObs captures deterministic frontend signals for comparison between
// a legacy web app and its Laravel for Go (Inertia/Views) replacement.
type BrowserPageObs struct {
	Path          string            `json:"path"`
	Title         string            `json:"title"`
	Canonical     string            `json:"canonical,omitempty"`
	Meta          map[string]string `json:"meta,omitempty"`
	TextExcerpt   string            `json:"text_excerpt"`
	TextSHA256    string            `json:"text_sha256"`
	ContainsCheck *bool             `json:"contains_check,omitempty"`
}

var (
	reTitleTag     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reCanonicalTag = regexp.MustCompile(`(?is)<link[^>]+rel=["']canonical["'][^>]+href=["']([^"']+)["']`)
	reMetaTag      = regexp.MustCompile(`(?is)<meta\s+([^>]+)>`)
	reAttrName     = regexp.MustCompile(`(?i)\b(?:name|property)=["']([^"']+)["']`)
	reAttrContent  = regexp.MustCompile(`(?i)\bcontent=["']([^"']*)["']`)
	reScriptStyle  = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>|<noscript[^>]*>.*?</noscript>`)
	reHTMLTags     = regexp.MustCompile(`(?s)<[^>]+>`)
	reWhitespace   = regexp.MustCompile(`\s+`)
)

// ProbeBrowser renders each requested page in headless Chrome/Chromium (using
// `--headless --dump-dom`) against a local or started loopback server and
// emits deterministic JSON observations for `go-anything gate`.
func ProbeBrowser(ctx context.Context, args []string, opts ProbeHTTPOptions, stdin io.Reader, stdout, stderr io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxManifestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifestBytes {
		return errors.New("probe-browser spec exceeds 1 MiB")
	}
	var spec BrowserProbeSpec
	if err := decodeStrictWithMaps(data, &spec, map[string]bool{"env": true}); err != nil {
		return fmt.Errorf("probe-browser spec: %w", err)
	}
	if len(spec.Pages) == 0 || len(spec.Pages) > 24 {
		return errors.New("probe-browser spec must contain 1 to 24 pages")
	}
	if err := spec.Normalize.validate(); err != nil {
		return err
	}

	chromeBin, err := findHeadlessBrowser()
	if err != nil {
		return err
	}

	srv := mergeProbeServerSpec(spec.Server, opts)
	mode, err := resolveProbeMode(srv, args)
	if err != nil {
		return err
	}
	timeout := 45 * time.Second
	if srv.TimeoutMS > 0 {
		timeout = time.Duration(srv.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var base string
	var cleanup func()
	if mode == "external" {
		base, err = validateLoopbackBaseURL(srv.BaseURL)
		if err != nil {
			return err
		}
	} else {
		if len(args) == 0 {
			return errors.New("expected a server command after -- or --url")
		}
		base, cleanup, err = startProbeServer(ctx, mode, srv, args, stderr)
		if err != nil {
			return err
		}
		defer cleanup()
		if mode != "port_stdout" {
			client := &http.Client{Timeout: 3 * time.Second}
			if err := waitForProbeServer(ctx, client, base, srv); err != nil {
				return err
			}
		}
	}

	observations := make([]BrowserPageObs, 0, len(spec.Pages))
	for i, page := range spec.Pages {
		if !strings.HasPrefix(page.Path, "/") || strings.HasPrefix(page.Path, "//") {
			return fmt.Errorf("page %d path %q must be a relative path", i+1, page.Path)
		}
		targetURL := base + page.Path
		dom, err := dumpDOMWithBrowser(ctx, chromeBin, targetURL, page.WaitMS)
		if err != nil {
			return fmt.Errorf("page %d (%s): %w", i+1, page.Path, err)
		}
		obs := extractBrowserObs(page, dom, spec.Normalize)
		observations = append(observations, obs)
	}

	out, err := json.Marshal(observations)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(out))
	return err
}

func findHeadlessBrowser() (string, error) {
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("probe-browser requires google-chrome or chromium on PATH")
}

func dumpDOMWithBrowser(ctx context.Context, bin, targetURL string, waitMS int) ([]byte, error) {
	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
		"--dump-dom",
	}
	if waitMS > 0 {
		args = append(args, fmt.Sprintf("--virtual-time-budget=%d", waitMS))
	}
	args = append(args, targetURL)
	cmd := exec.CommandContext(ctx, bin, args...)
	configureProcessGroup(cmd)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, truncateStr(strings.TrimSpace(errBuf.String()), 200))
	}
	return out.Bytes(), nil
}

func extractBrowserObs(req BrowserPageReq, dom []byte, norm NormalizeSpec) BrowserPageObs {
	htmlStr := string(dom)
	obs := BrowserPageObs{Path: req.Path}
	if m := reTitleTag.FindStringSubmatch(htmlStr); len(m) == 2 {
		obs.Title = strings.TrimSpace(reWhitespace.ReplaceAllString(m[1], " "))
	}
	if m := reCanonicalTag.FindStringSubmatch(htmlStr); len(m) == 2 {
		obs.Canonical = strings.TrimSpace(m[1])
	}
	meta := make(map[string]string)
	for _, m := range reMetaTag.FindAllStringSubmatch(htmlStr, -1) {
		attrs := m[1]
		nm := reAttrName.FindStringSubmatch(attrs)
		cm := reAttrContent.FindStringSubmatch(attrs)
		if len(nm) == 2 && len(cm) == 2 {
			k := strings.ToLower(strings.TrimSpace(nm[1]))
			if k == "description" || strings.HasPrefix(k, "og:") || strings.HasPrefix(k, "twitter:") || k == "robots" {
				meta[k] = strings.TrimSpace(cm[1])
			}
		}
	}
	if len(meta) > 0 {
		obs.Meta = meta
	}

	cleaned := reScriptStyle.ReplaceAllString(htmlStr, " ")
	text := reHTMLTags.ReplaceAllString(cleaned, " ")
	text = strings.TrimSpace(reWhitespace.ReplaceAllString(text, " "))
	if !norm.isEmpty() {
		text = string(applyPayloadNormalizer([]byte(text), norm))
	}
	obs.TextSHA256 = digest([]byte(text))
	obs.TextExcerpt = truncateStr(text, cmp.Or(512, len(text)))
	if req.CheckText != "" {
		found := strings.Contains(text, req.CheckText)
		obs.ContainsCheck = new(found)
	}
	return obs
}
