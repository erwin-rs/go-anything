package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// NormalizeSpec controls explicit, auditable normalization of dynamic output
// fields (UUIDs, timestamps, CSRF tokens, Laravel encrypted cookies, JSON key
// ordering, float tolerances, and selected HTTP headers).
type NormalizeSpec struct {
	Masks           []string       `json:"masks,omitempty"`
	Regex           []RegexReplace `json:"regex,omitempty"`
	JSONSemantic    bool           `json:"json_semantic,omitzero"`
	FloatTolerance  float64        `json:"float_tolerance,omitzero"`
	IgnoreJSONPaths []string       `json:"ignore_json_paths,omitempty"`
	IgnoreHeaders   []string       `json:"ignore_headers,omitempty"`
	TrimWhitespace  bool           `json:"trim_whitespace,omitzero"`
}

// RegexReplace replaces regex matches with a deterministic placeholder.
type RegexReplace struct {
	Pattern string `json:"pattern"`
	Replace string `json:"replace"`
}

func (n NormalizeSpec) isEmpty() bool {
	return len(n.Masks) == 0 && len(n.Regex) == 0 && !n.JSONSemantic &&
		n.FloatTolerance == 0 && len(n.IgnoreJSONPaths) == 0 &&
		len(n.IgnoreHeaders) == 0 && !n.TrimWhitespace
}

func (n NormalizeSpec) validate() error {
	for _, mask := range n.Masks {
		if _, ok := builtinMasks[mask]; !ok {
			return fmt.Errorf("unknown normalize mask %q", mask)
		}
	}
	for i, rr := range n.Regex {
		if rr.Pattern == "" {
			return fmt.Errorf("normalize regex %d has empty pattern", i+1)
		}
		if _, err := regexp.Compile(rr.Pattern); err != nil {
			return fmt.Errorf("normalize regex %d: %w", i+1, err)
		}
	}
	if n.FloatTolerance < 0 || math.IsNaN(n.FloatTolerance) || math.IsInf(n.FloatTolerance, 0) {
		return fmt.Errorf("float_tolerance must be a finite nonnegative number")
	}
	return nil
}

// Summary returns a deterministic list of active normalizers so gate reports
// never silently weaken a parity check.
func (n NormalizeSpec) Summary() []string {
	var items []string
	for _, m := range n.Masks {
		items = append(items, "mask:"+m)
	}
	if len(n.Regex) > 0 {
		items = append(items, fmt.Sprintf("regex:%d", len(n.Regex)))
	}
	if n.JSONSemantic {
		items = append(items, "json_semantic")
	}
	if n.FloatTolerance > 0 {
		items = append(items, fmt.Sprintf("float_tolerance:%g", n.FloatTolerance))
	}
	if len(n.IgnoreJSONPaths) > 0 {
		items = append(items, fmt.Sprintf("ignore_json_paths:%d", len(n.IgnoreJSONPaths)))
	}
	if len(n.IgnoreHeaders) > 0 {
		items = append(items, fmt.Sprintf("ignore_headers:%d", len(n.IgnoreHeaders)))
	}
	if n.TrimWhitespace {
		items = append(items, "trim_whitespace")
	}
	return items
}

type maskRule struct {
	re      *regexp.Regexp
	replace string
}

var builtinMasks = map[string]maskRule{
	"uuid": {
		re:      regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`),
		replace: "<UUID>",
	},
	"rfc3339": {
		re:      regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`),
		replace: "<TIMESTAMP>",
	},
	"timestamp": {
		re:      regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`),
		replace: "<TIMESTAMP>",
	},
	"http_date": {
		re:      regexp.MustCompile(`\b(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun), \d{2} (?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) \d{4} \d{2}:\d{2}:\d{2} GMT\b`),
		replace: "<HTTP_DATE>",
	},
	"jwt": {
		re:      regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`),
		replace: "<JWT>",
	},
	"csrf": {
		re:      regexp.MustCompile(`(name=["'](?:_token|csrf_token|csrfmiddlewaretoken)["'][^>]*value=["'])([^"']+)(["'])`),
		replace: `${1}<CSRF_TOKEN>${3}`,
	},
	"laravel_cookie": {
		re:      regexp.MustCompile(`((?:laravel_session|XSRF-TOKEN)=)([^;\s"']+)`),
		replace: `${1}<LARAVEL_COOKIE>`,
	},
	"port": {
		re:      regexp.MustCompile(`(127\.0\.0\.1|localhost):\d{2,5}`),
		replace: `${1}:<PORT>`,
	},
	"hex32": {
		re:      regexp.MustCompile(`\b[0-9a-f]{32,64}\b`),
		replace: "<HEX>",
	},
}

func (n NormalizeSpec) merge(override *NormalizeSpec) NormalizeSpec {
	if override == nil || override.isEmpty() {
		return n
	}
	merged := NormalizeSpec{
		Masks:           append(slices.Clone(n.Masks), override.Masks...),
		Regex:           append(slices.Clone(n.Regex), override.Regex...),
		JSONSemantic:    n.JSONSemantic || override.JSONSemantic,
		FloatTolerance:  max(n.FloatTolerance, override.FloatTolerance),
		IgnoreJSONPaths: append(slices.Clone(n.IgnoreJSONPaths), override.IgnoreJSONPaths...),
		IgnoreHeaders:   append(slices.Clone(n.IgnoreHeaders), override.IgnoreHeaders...),
		TrimWhitespace:  n.TrimWhitespace || override.TrimWhitespace,
	}
	return merged
}

func applyStreamNormalizer(raw []byte, spec NormalizeSpec) []byte {
	if spec.isEmpty() {
		return raw
	}
	// If the stream is a probe-http observation array, normalize headers and
	// decoded bodies cleanly inside each response before re-encoding.
	if normalized, ok := normalizeHTTPProbePayload(raw, spec); ok {
		return normalized
	}
	return applyPayloadNormalizer(raw, spec)
}

func applyPayloadNormalizer(raw []byte, spec NormalizeSpec) []byte {
	out := raw
	if len(spec.Masks) > 0 || len(spec.Regex) > 0 {
		text := string(out)
		for _, name := range spec.Masks {
			if rule, ok := builtinMasks[name]; ok {
				text = rule.re.ReplaceAllString(text, rule.replace)
			}
		}
		for _, rr := range spec.Regex {
			if re, err := regexp.Compile(rr.Pattern); err == nil {
				text = re.ReplaceAllString(text, rr.Replace)
			}
		}
		out = []byte(text)
	}
	if spec.TrimWhitespace {
		out = bytes.TrimSpace(out)
	}
	if spec.JSONSemantic || len(spec.IgnoreJSONPaths) > 0 {
		if canonical, ok := canonicalizeJSON(out, spec.IgnoreJSONPaths); ok {
			out = canonical
		}
	}
	return out
}

func normalizeHTTPProbePayload(raw []byte, spec NormalizeSpec) ([]byte, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' {
		return nil, false
	}
	var responses []probeResponse
	if err := json.Unmarshal(trimmed, &responses); err != nil || len(responses) == 0 {
		return nil, false
	}
	// Heuristic check: a probeResponse array always has Status >= 100.
	for _, r := range responses {
		if r.Status < 100 || r.Status > 599 {
			return nil, false
		}
	}
	ignored := make(map[string]bool, len(spec.IgnoreHeaders))
	for _, h := range spec.IgnoreHeaders {
		ignored[http.CanonicalHeaderKey(h)] = true
	}
	for i := range responses {
		if len(responses[i].Headers) > 0 {
			for k, vals := range responses[i].Headers {
				if ignored[http.CanonicalHeaderKey(k)] {
					delete(responses[i].Headers, k)
					continue
				}
				for vi, v := range vals {
					vals[vi] = string(applyPayloadNormalizer([]byte(v), NormalizeSpec{
						Masks: spec.Masks,
						Regex: spec.Regex,
					}))
				}
			}
			if len(responses[i].Headers) == 0 {
				responses[i].Headers = nil
			}
		}
		if len(responses[i].Body) > 0 {
			responses[i].Body = applyPayloadNormalizer(responses[i].Body, spec)
		}
	}
	encoded, err := json.Marshal(responses)
	if err != nil {
		return nil, false
	}
	return append(encoded, '\n'), true
}

func canonicalizeJSON(raw []byte, ignorePaths []string) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	if len(ignorePaths) > 0 {
		value = stripJSONPaths(value, "$", ignorePaths)
	}
	// encoding/json.Marshal sorts map keys deterministically.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, false
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), true
}

func stripJSONPaths(v any, current string, patterns []string) any {
	if matchesAnyJSONPath(current, patterns) {
		return "<IGNORED>"
	}
	switch node := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, child := range node {
			childPath := current + "." + k
			if matchesAnyJSONPath(childPath, patterns) {
				continue
			}
			out[k] = stripJSONPaths(child, childPath, patterns)
		}
		return out
	case []any:
		out := make([]any, len(node))
		for i, child := range node {
			childPath := fmt.Sprintf("%s[%d]", current, i)
			out[i] = stripJSONPaths(child, childPath, patterns)
		}
		return out
	default:
		return v
	}
}

func matchesAnyJSONPath(path string, patterns []string) bool {
	for _, p := range patterns {
		if matchJSONPath(path, p) {
			return true
		}
	}
	return false
}

// matchJSONPath matches simple JSONPath patterns such as $.created_at,
// $.items[*].id, $.*.timestamp, or bare field names like $.meta.request_id.
func matchJSONPath(path, pattern string) bool {
	if path == pattern {
		return true
	}
	normPath := normalizePathWildcards(path)
	if normPath == pattern {
		return true
	}
	pSegs := strings.Split(pattern, ".")
	vSegs := strings.Split(normPath, ".")
	if len(pSegs) != len(vSegs) {
		return false
	}
	for i := range pSegs {
		if pSegs[i] == "*" || pSegs[i] == vSegs[i] {
			continue
		}
		if strings.HasSuffix(pSegs[i], "[*]") && strings.TrimSuffix(pSegs[i], "[*]") == strings.TrimSuffix(vSegs[i], "[*]") {
			continue
		}
		return false
	}
	return true
}

var indexSegmentRE = regexp.MustCompile(`\[\d+\]`)

func normalizePathWildcards(path string) string {
	return indexSegmentRE.ReplaceAllString(path, "[*]")
}

func streamsEqualNormalized(left, right []byte, spec NormalizeSpec) bool {
	if spec.isEmpty() {
		return bytes.Equal(left, right)
	}
	normL := applyStreamNormalizer(left, spec)
	normR := applyStreamNormalizer(right, spec)
	if bytes.Equal(normL, normR) {
		return true
	}
	if spec.FloatTolerance > 0 {
		return jsonEqualWithFloatTolerance(normL, normR, spec.FloatTolerance)
	}
	return false
}

func jsonEqualWithFloatTolerance(a, b []byte, tol float64) bool {
	decA := json.NewDecoder(bytes.NewReader(a))
	decA.UseNumber()
	decB := json.NewDecoder(bytes.NewReader(b))
	decB.UseNumber()
	var va, vb any
	if err := decA.Decode(&va); err != nil {
		return false
	}
	if err := decB.Decode(&vb); err != nil {
		return false
	}
	return valuesEqualFloatTol(va, vb, tol)
}

func valuesEqualFloatTol(a, b any, tol float64) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		if x == y {
			return true
		}
		// Keep integers exact; apply tolerance to floats.
		xi, xIntErr := x.Int64()
		yi, yIntErr := y.Int64()
		if xIntErr == nil && yIntErr == nil {
			return xi == yi
		}
		xf, err1 := x.Float64()
		yf, err2 := y.Float64()
		if err1 != nil || err2 != nil {
			return false
		}
		diff := math.Abs(xf - yf)
		scale := max(1.0, max(math.Abs(xf), math.Abs(yf)))
		return diff <= tol*scale
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, exists := y[k]
			if !exists || !valuesEqualFloatTol(xv, yv, tol) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !valuesEqualFloatTol(x[i], y[i], tol) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
