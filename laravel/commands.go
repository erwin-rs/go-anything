package goanything

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"

	"go.laravel.com/console"
)

// StatusCommand prints the Strangler Fig migration status inside a Laravel for
// Go application via `laravel go-anything:status [--json]`.
type StatusCommand struct {
	pkg    *Package
	asJSON bool
}

func (*StatusCommand) Name() string { return "go-anything:status" }
func (*StatusCommand) Description() string {
	return "Show Strangler Fig upstream, unit kill switches, fallback rate, and shadow stats"
}

func (s *StatusCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&s.asJSON, "json", false, "Emit migration status as JSON")
}

func (s *StatusCommand) Run(_ context.Context, c *console.Console) error {
	cfg := s.pkg.ConfigSnapshot()
	stats := s.pkg.Stats()

	type statusPayload struct {
		LegacyURL     string   `json:"legacy_url"`
		ShadowEnabled bool     `json:"shadow_enabled"`
		Units         []string `json:"units"`
		JournalPath   string   `json:"journal_path"`
		Stats         Stats    `json:"stats"`
	}
	unitIDs := make([]string, len(cfg.Units))
	for i, u := range cfg.Units {
		unitIDs[i] = u.ID
	}
	payload := statusPayload{
		LegacyURL:     cfg.LegacyURL,
		ShadowEnabled: cfg.ShadowEnabled,
		Units:         unitIDs,
		JournalPath:   cfg.JournalPath,
		Stats:         stats,
	}

	if s.asJSON {
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		c.Line(string(b))
		return nil
	}

	c.Infof("Go Anything Strangler Fig Status")
	c.Line(fmt.Sprintf("  Legacy upstream : %s", emptyFallback(cfg.LegacyURL, "(disabled)")))
	c.Line(fmt.Sprintf("  Shadow mirroring: %v", cfg.ShadowEnabled))
	c.Line(fmt.Sprintf("  Guarded units   : %d (%v)", len(unitIDs), unitIDs))
	c.Line(fmt.Sprintf("  Requests        : go=%d legacy=%d kill_switch=%d fallback_rate=%.1f%%",
		stats.GoHits, stats.LegacyHits, stats.KillSwitchHits, stats.FallbackRate*100))
	c.Line(fmt.Sprintf("  Shadow parity   : comparisons=%d mismatches=%d",
		stats.ShadowComparisons, stats.ShadowMismatches))
	return nil
}

// FallbackCommand summarizes recorded entries in the fallback journal so an
// agent can see which routes still fall through to the legacy upstream.
type FallbackCommand struct {
	pkg    *Package
	asJSON bool
}

func (*FallbackCommand) Name() string { return "go-anything:fallbacks" }
func (*FallbackCommand) Description() string {
	return "Summarize unmigrated routes recorded in the fallback journal"
}

func (f *FallbackCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&f.asJSON, "json", false, "Emit fallback summary as JSON")
}

func (f *FallbackCommand) Run(_ context.Context, c *console.Console) error {
	cfg := f.pkg.ConfigSnapshot()
	type routeHit struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Reason string `json:"reason"`
		Count  int    `json:"count"`
	}
	counts := make(map[string]*routeHit)
	file, err := os.Open(cfg.JournalPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if file != nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			var entry FallbackEntry
			if json.Unmarshal(scanner.Bytes(), &entry) != nil {
				continue
			}
			key := entry.Method + " " + entry.Path + " " + entry.Reason
			if hit, ok := counts[key]; ok {
				hit.Count++
			} else {
				counts[key] = &routeHit{Method: entry.Method, Path: entry.Path, Reason: entry.Reason, Count: 1}
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}

	rows := make([]routeHit, 0, len(counts))
	for _, h := range counts {
		rows = append(rows, *h)
	}
	slices.SortFunc(rows, func(a, b routeHit) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if a.Path != b.Path {
			if a.Path < b.Path {
				return -1
			}
			return 1
		}
		return 0
	})

	if f.asJSON {
		b, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return err
		}
		c.Line(string(b))
		return nil
	}
	if len(rows) == 0 {
		c.Success("No legacy fallback hits recorded.")
		return nil
	}
	for _, row := range rows {
		c.Line(fmt.Sprintf("%4d  %-6s  %s  (%s)", row.Count, row.Method, row.Path, row.Reason))
	}
	return nil
}

func emptyFallback(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
