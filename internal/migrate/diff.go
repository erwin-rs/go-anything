package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxUnifiedDiffBytes = 4096
	maxJSONDiffEntries  = 24
)

// StreamDiff gives coding agents an actionable, bounded diff when a case diverges.
type StreamDiff struct {
	Stream        string          `json:"stream"`
	Kind          string          `json:"kind"`
	RootCause     string          `json:"root_cause"`
	Summary       string          `json:"summary"`
	BaselineExit  *int            `json:"baseline_exit,omitempty"`
	CandidateExit *int            `json:"candidate_exit,omitempty"`
	BaselineHash  string          `json:"baseline_sha256,omitempty"`
	CandidateHash string          `json:"candidate_sha256,omitempty"`
	Unified       string          `json:"unified,omitempty"`
	JSONDiffs     []JSONPathDiff  `json:"json_diffs,omitempty"`
	HTTPDiffs     []HTTPProbeDiff `json:"http_diffs,omitempty"`
}

// JSONPathDiff pinpoints a structural difference inside JSON payloads.
type JSONPathDiff struct {
	Path      string `json:"path"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
}

// HTTPProbeDiff pinpoints divergences inside a probe-http sequence.
type HTTPProbeDiff struct {
	Index           int            `json:"index"`
	BaselineStatus  int            `json:"baseline_status,omitzero"`
	CandidateStatus int            `json:"candidate_status,omitzero"`
	HeaderDiffs     []JSONPathDiff `json:"header_diffs,omitempty"`
	BodyRootCause   string         `json:"body_root_cause,omitempty"`
	BodySummary     string         `json:"body_summary,omitempty"`
	BodyJSONDiffs   []JSONPathDiff `json:"body_json_diffs,omitempty"`
	BodyUnified     string         `json:"body_unified,omitempty"`
}

// MismatchGroup aggregates failing cases that share the same likely cause so an
// agent can fix the highest-impact defect first.
type MismatchGroup struct {
	ID        int      `json:"id"`
	Stream    string   `json:"stream"`
	RootCause string   `json:"root_cause"`
	Summary   string   `json:"summary"`
	Cases     []string `json:"cases"`
}

// CompareOptions tunes diagnostic richness and redaction for CompareWithOptions.
type CompareOptions struct {
	IncludeDiffs bool
	Redact       bool
	CaseID       string
}

func buildStreamDiff(stream string, baseline, candidate []byte, spec NormalizeSpec, redact bool) StreamDiff {
	normB := applyStreamNormalizer(baseline, spec)
	normC := applyStreamNormalizer(candidate, spec)
	diff := StreamDiff{
		Stream:        stream,
		BaselineHash:  digest(normB)[:12],
		CandidateHash: digest(normC)[:12],
	}

	if httpDiffs, cause, summary, ok := diffHTTPProbe(normB, normC, redact); ok {
		diff.Kind = "http-probe"
		diff.RootCause = cause
		diff.Summary = summary
		diff.HTTPDiffs = httpDiffs
		return diff
	}

	if jsonDiffs, cause, summary, ok := diffJSONPayloads(normB, normC, redact); ok {
		diff.Kind = "json"
		diff.RootCause = cause
		diff.Summary = summary
		diff.JSONDiffs = jsonDiffs
		return diff
	}

	if !utf8.Valid(normB) || !utf8.Valid(normC) || bytes.ContainsRune(normB, 0) || bytes.ContainsRune(normC, 0) {
		diff.Kind = "binary"
		diff.RootCause = "binary_content"
		diff.Summary = fmt.Sprintf("binary mismatch (%d bytes vs %d bytes, first diff at byte %d)",
			len(normB), len(normC), firstDiffByte(normB, normC))
		return diff
	}

	diff.Kind = "text"
	diff.RootCause = classifyTextDiff(string(normB), string(normC))
	if redact {
		diff.Summary = fmt.Sprintf("text differs (%s: %d bytes/%d lines vs %d bytes/%d lines)",
			diff.RootCause, len(normB), countLines(normB), len(normC), countLines(normC))
		return diff
	}
	diff.Unified, diff.Summary = buildUnifiedDiff(string(normB), string(normC))
	return diff
}

func diffHTTPProbe(a, b []byte, redact bool) ([]HTTPProbeDiff, string, string, bool) {
	var ra, rb []probeResponse
	if err := json.Unmarshal(bytes.TrimSpace(a), &ra); err != nil || len(ra) == 0 {
		return nil, "", "", false
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &rb); err != nil || len(rb) == 0 {
		return nil, "", "", false
	}
	for _, r := range ra {
		if r.Status < 100 || r.Status > 599 {
			return nil, "", "", false
		}
	}
	for _, r := range rb {
		if r.Status < 100 || r.Status > 599 {
			return nil, "", "", false
		}
	}

	var diffs []HTTPProbeDiff
	cause := "http_body"
	maxLen := max(len(ra), len(rb))
	for i := range maxLen {
		if i >= len(ra) || i >= len(rb) {
			diffs = append(diffs, HTTPProbeDiff{
				Index:       i + 1,
				BodySummary: fmt.Sprintf("response count differs (%d vs %d)", len(ra), len(rb)),
			})
			cause = "http_sequence_length"
			continue
		}
		la, lb := ra[i], rb[i]
		hd := HTTPProbeDiff{Index: i + 1}
		changed := false
		if la.Status != lb.Status {
			hd.BaselineStatus = la.Status
			hd.CandidateStatus = lb.Status
			cause = "http_status"
			changed = true
		}
		headerKeys := make(map[string]struct{})
		for k := range la.Headers {
			headerKeys[k] = struct{}{}
		}
		for k := range lb.Headers {
			headerKeys[k] = struct{}{}
		}
		for _, k := range slices.Sorted(maps.Keys(headerKeys)) {
			va, vb := la.Headers[k], lb.Headers[k]
			if !slices.Equal(va, vb) {
				hd.HeaderDiffs = append(hd.HeaderDiffs, JSONPathDiff{
					Path:      k,
					Baseline:  formatVal(strings.Join(va, ", "), redact),
					Candidate: formatVal(strings.Join(vb, ", "), redact),
				})
				if cause == "http_body" {
					cause = "http_header"
				}
				changed = true
			}
		}
		if !bytes.Equal(la.Body, lb.Body) || la.BodySHA256 != lb.BodySHA256 {
			changed = true
			if la.BodySHA256 != "" || lb.BodySHA256 != "" {
				hd.BodyRootCause = "large_body_hash"
				hd.BodySummary = fmt.Sprintf("body digest differs (%s/%dB vs %s/%dB)", la.BodySHA256, la.BodyBytes, lb.BodySHA256, lb.BodyBytes)
			} else if jdiffs, jcause, jsum, ok := diffJSONPayloads(la.Body, lb.Body, redact); ok {
				hd.BodyRootCause = jcause
				hd.BodySummary = jsum
				hd.BodyJSONDiffs = jdiffs
				if cause == "http_body" {
					cause = jcause
				}
			} else if utf8.Valid(la.Body) && utf8.Valid(lb.Body) {
				hd.BodyRootCause = classifyTextDiff(string(la.Body), string(lb.Body))
				if redact {
					hd.BodySummary = fmt.Sprintf("body text differs (%dB vs %dB)", len(la.Body), len(lb.Body))
				} else {
					hd.BodyUnified, hd.BodySummary = buildUnifiedDiff(string(la.Body), string(lb.Body))
				}
			} else {
				hd.BodyRootCause = "binary_content"
				hd.BodySummary = fmt.Sprintf("binary body differs (%dB vs %dB)", len(la.Body), len(lb.Body))
			}
		}
		if changed {
			diffs = append(diffs, hd)
		}
	}
	if len(diffs) == 0 {
		return nil, "", "", false
	}
	first := diffs[0]
	var parts []string
	if first.BaselineStatus != first.CandidateStatus {
		parts = append(parts, fmt.Sprintf("status %d vs %d", first.BaselineStatus, first.CandidateStatus))
	}
	if len(first.HeaderDiffs) > 0 {
		parts = append(parts, fmt.Sprintf("header %s", first.HeaderDiffs[0].Path))
	}
	if first.BodySummary != "" {
		parts = append(parts, first.BodySummary)
	}
	summary := fmt.Sprintf("HTTP #%d: %s", first.Index, strings.Join(parts, "; "))
	if len(diffs) > 1 {
		summary += fmt.Sprintf(" (+%d more requests)", len(diffs)-1)
	}
	return diffs, cause, summary, true
}

func diffJSONPayloads(a, b []byte, redact bool) ([]JSONPathDiff, string, string, bool) {
	decA := json.NewDecoder(bytes.NewReader(a))
	decA.UseNumber()
	decB := json.NewDecoder(bytes.NewReader(b))
	decB.UseNumber()
	var va, vb any
	if err := decA.Decode(&va); err != nil {
		return nil, "", "", false
	}
	if err := decB.Decode(&vb); err != nil {
		return nil, "", "", false
	}
	var diffs []JSONPathDiff
	collectJSONDiffs("$", va, vb, redact, &diffs)
	if len(diffs) == 0 {
		// Semantically equal JSON, so the raw byte difference is formatting/key-order/escaping.
		cause := "json_formatting"
		if strings.Contains(string(b), `\u003c`) != strings.Contains(string(a), `\u003c`) {
			cause = "html_escape"
		} else if bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b)) {
			cause = "trailing_newline"
		} else {
			cause = "json_key_order"
		}
		return nil, cause, fmt.Sprintf("semantically equal JSON differs in serialization (%s)", cause), true
	}
	cause := classifyJSONDiff(diffs[0])
	summary := fmt.Sprintf("JSON %s differs (%s vs %s)", diffs[0].Path, diffs[0].Baseline, diffs[0].Candidate)
	if len(diffs) > 1 {
		summary += fmt.Sprintf(" (+%d more paths)", len(diffs)-1)
	}
	return diffs, cause, summary, true
}

func collectJSONDiffs(path string, a, b any, redact bool, out *[]JSONPathDiff) {
	if len(*out) >= maxJSONDiffEntries {
		return
	}
	if a == nil && b == nil {
		return
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			*out = append(*out, JSONPathDiff{Path: path, Baseline: formatJSONAny(a, redact), Candidate: formatJSONAny(b, redact)})
			return
		}
		keys := make(map[string]struct{}, len(x)+len(y))
		for k := range x {
			keys[k] = struct{}{}
		}
		for k := range y {
			keys[k] = struct{}{}
		}
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			xv, okX := x[k]
			yv, okY := y[k]
			childPath := path + "." + k
			if !okX {
				*out = append(*out, JSONPathDiff{Path: childPath, Baseline: "<missing>", Candidate: formatJSONAny(yv, redact)})
			} else if !okY {
				*out = append(*out, JSONPathDiff{Path: childPath, Baseline: formatJSONAny(xv, redact), Candidate: "<missing>"})
			} else {
				collectJSONDiffs(childPath, xv, yv, redact, out)
			}
			if len(*out) >= maxJSONDiffEntries {
				return
			}
		}
	case []any:
		y, ok := b.([]any)
		if !ok {
			*out = append(*out, JSONPathDiff{Path: path, Baseline: formatJSONAny(a, redact), Candidate: formatJSONAny(b, redact)})
			return
		}
		n := max(len(x), len(y))
		for i := range n {
			childPath := fmt.Sprintf("%s[%d]", path, i)
			if i >= len(x) {
				*out = append(*out, JSONPathDiff{Path: childPath, Baseline: "<missing>", Candidate: formatJSONAny(y[i], redact)})
			} else if i >= len(y) {
				*out = append(*out, JSONPathDiff{Path: childPath, Baseline: formatJSONAny(x[i], redact), Candidate: "<missing>"})
			} else {
				collectJSONDiffs(childPath, x[i], y[i], redact, out)
			}
			if len(*out) >= maxJSONDiffEntries {
				return
			}
		}
	default:
		if a != b {
			*out = append(*out, JSONPathDiff{Path: path, Baseline: formatJSONAny(a, redact), Candidate: formatJSONAny(b, redact)})
		}
	}
}

func classifyJSONDiff(d JSONPathDiff) string {
	if (d.Baseline == "[]" && d.Candidate == "null") || (d.Baseline == "null" && d.Candidate == "[]") {
		return "json_null_vs_empty_array"
	}
	if d.Baseline == "<missing>" || d.Candidate == "<missing>" {
		return "json_missing_field"
	}
	return "json_value"
}

func classifyTextDiff(a, b string) string {
	if strings.TrimRight(a, "\r\n") == strings.TrimRight(b, "\r\n") {
		return "trailing_newline"
	}
	if strings.ReplaceAll(a, "\r\n", "\n") == strings.ReplaceAll(b, "\r\n", "\n") {
		return "line_endings"
	}
	if strings.TrimSpace(a) == strings.TrimSpace(b) {
		return "whitespace"
	}
	if strings.EqualFold(a, b) {
		return "letter_case"
	}
	return "text_content"
}

func buildUnifiedDiff(a, b string) (string, string) {
	linesA := strings.Split(a, "\n")
	linesB := strings.Split(b, "\n")
	var buf strings.Builder
	buf.WriteString("--- baseline\n+++ candidate\n")
	firstLine := -1
	diffs := 0
	n := max(len(linesA), len(linesB))
	for i := range n {
		var la, lb string
		hasA, hasB := i < len(linesA), i < len(linesB)
		if hasA {
			la = linesA[i]
		}
		if hasB {
			lb = linesB[i]
		}
		if hasA && hasB && la == lb {
			continue
		}
		if firstLine == -1 {
			firstLine = i + 1
		}
		diffs++
		if buf.Len() < maxUnifiedDiffBytes {
			fmt.Fprintf(&buf, "@@ line %d @@\n", i+1)
			if hasA {
				fmt.Fprintf(&buf, "-%s\n", truncateStr(la, 240))
			}
			if hasB {
				fmt.Fprintf(&buf, "+%s\n", truncateStr(lb, 240))
			}
		}
	}
	unified := buf.String()
	if len(unified) > maxUnifiedDiffBytes {
		unified = unified[:maxUnifiedDiffBytes] + "\n... (truncated)\n"
	}
	summary := fmt.Sprintf("differs at line %d (%d differing line(s))", max(1, firstLine), diffs)
	return unified, summary
}

func groupMismatches(cases []CaseComparison) []MismatchGroup {
	type groupKey struct {
		stream, cause, summary string
	}
	order := []groupKey{}
	grouped := make(map[groupKey][]string)
	for _, c := range cases {
		for _, d := range c.Diffs {
			k := groupKey{stream: d.Stream, cause: d.RootCause, summary: d.Summary}
			if _, exists := grouped[k]; !exists {
				order = append(order, k)
			}
			grouped[k] = append(grouped[k], c.ID)
		}
	}
	if len(order) == 0 {
		return nil
	}
	groups := make([]MismatchGroup, 0, len(order))
	for _, k := range order {
		groups = append(groups, MismatchGroup{
			Stream:    k.stream,
			RootCause: k.cause,
			Summary:   k.summary,
			Cases:     grouped[k],
		})
	}
	slices.SortFunc(groups, func(a, b MismatchGroup) int {
		if len(a.Cases) != len(b.Cases) {
			return len(b.Cases) - len(a.Cases)
		}
		return strings.Compare(a.RootCause+a.Summary, b.RootCause+b.Summary)
	})
	for i := range groups {
		groups[i].ID = i + 1
	}
	return groups
}

func formatJSONAny(v any, redact bool) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%T", v)
	}
	if redact {
		return fmt.Sprintf("<%T:%s>", v, digest(b)[:8])
	}
	return truncateStr(string(b), 120)
}

func formatVal(s string, redact bool) string {
	if redact {
		return fmt.Sprintf("<redacted:%dB:%s>", len(s), digest([]byte(s))[:8])
	}
	return truncateStr(s, 120)
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func firstDiffByte(a, b []byte) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	return bytes.Count(b, []byte{'\n'}) + 1
}
