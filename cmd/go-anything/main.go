package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/erwin-rs/go-anything/internal/mcpserver"
	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/erwin-rs/go-anything/skills/go-anything"
)

const defaultVersion = "1.0.0"

var (
	buildVersion    string
	pseudoVersionRE = regexp.MustCompile(`(?:^v?0\.0\.0-|\d{14}-[0-9a-f]{12})`)
)

func resolveVersion(override, mainVersion string) string {
	if v := strings.TrimSpace(override); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	v := strings.TrimSpace(mainVersion)
	if v != "" && v != "(devel)" && !strings.Contains(v, "+dirty") && !pseudoVersionRE.MatchString(v) {
		return strings.TrimPrefix(v, "v")
	}
	return defaultVersion
}

func currentVersion() string {
	var mainVersion string
	if info, ok := debug.ReadBuildInfo(); ok {
		mainVersion = info.Main.Version
	}
	return resolveVersion(buildVersion, mainVersion)
}

const usage = `Usage: go-anything <command> [options]

Commands:
  init            Initialize a Laravel for Go migration workspace and target profile.
  analyze         Inspect frameworks, routes, tables, dependencies, and Laravel Go fit.
  obligations     Track, check, bind, waive, or attest discovered migration obligations.
  next            Recommend the single next deterministic migration step.
  rules           List or add persistent behavioral rules in migration/RULES.md.
  explain         Read modular guides (laravel-go, strangler-fig, whole-app, lang/*).
  doctor          Verify Go 1.27+, Laravel CLI, Node.js, DB tools, and headless Chrome.
  setup           Install the go-anything skill and print MCP client setup commands.
  app             Verify and lift a whole application across ordered migration units.
  probe-http      Record a local HTTP server response sequence (v1 & v2).
  probe-db        Snapshot and compare SQLite/PostgreSQL schema and rows.
  probe-browser   Render pages in headless Chromium/Chrome and capture DOM/SEO signals.
  effects         Capture outbound HTTP, SMTP, and filesystem side effects.
  record-traffic  Record live traffic through a proxy into probe-http fixtures.
  fuzz            Emit cross-language edge-case trap payloads and HTTP trap suites.
  bench           Benchmark baseline vs candidate latency and binary size.
  report          Generate a PR-ready Markdown migration report.
  skill           Print the migration workflow for a coding agent.
  inventory       List source languages and project markers.
  capture         Run the baseline or candidate cases and write evidence.
  compare         Compare validated evidence and report any differences.
  diff            Inspect structured mismatches, root-cause groups, and unified diffs.
  gate            Require matching evidence (0 ready, 1 mismatch, 2 error).
  contract        Compute, lock (--write), or verify (--check) the baseline contract digest.
  mcp             Serve migration tools over MCP stdio.
  version         Print the version. Also available as --version.
  help            Show help for a command. Also available as --help.

Run go-anything help <command> for command options.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	command, args := args[0], args[1:]
	if command == "help" {
		if len(args) > 1 {
			return fail(stderr, command, errors.New("expected at most one command"))
		}
		if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
			_, _ = io.WriteString(stdout, usage)
			return 0
		}
		command, args = args[0], []string{"--help"}
	}
	switch command {
	case "--help", "-h":
		if len(args) > 0 {
			return fail(stderr, "help", fmt.Errorf("unexpected argument %q", args[0]))
		}
		_, _ = io.WriteString(stdout, usage)
		return 0
	case "explain":
		return runExplain(args, stdout, stderr)
	case "next":
		return runNext(ctx, args, stdout, stderr)
	case "rules":
		return runRules(args, stdout, stderr)
	case "doctor":
		return runDoctor(ctx, args, stdout, stderr)
	case "setup":
		return runSetup(args, stdout, stderr)
	case "fuzz":
		return runFuzz(args, stdout, stderr)
	case "bench":
		return runBench(ctx, args, stdout, stderr)
	case "report":
		return runReport(ctx, args, stdout, stderr)
	case "init":
		return runInit(ctx, args, stdout, stderr)
	case "analyze":
		return runAnalyze(ctx, args, stdout, stderr)
	case "obligations":
		return runObligations(ctx, args, stdout, stderr)
	case "app":
		return runApp(ctx, args, stdout, stderr)
	case "probe-http":
		return runHTTPProbe(ctx, args, stdout, stderr)
	case "probe-db":
		return runProbeDB(ctx, args, stdout, stderr)
	case "probe-browser":
		return runProbeBrowser(ctx, args, stdout, stderr)
	case "effects":
		return runEffects(ctx, args, stdout, stderr)
	case "record-traffic":
		return runRecordTraffic(ctx, args, stdout, stderr)
	case "--version":
		command = "version"
	case "inventory", "capture", "compare", "diff", "gate", "contract", "mcp", "skill", "version":
	default:
		return fail(stderr, "", fmt.Errorf("unknown command %q (see go-anything --help)", command))
	}

	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var root, manifest, side, caseID, checkSHA string
	var allowExec, redact, writeLock bool
	hasRoot := command != "version" && command != "skill"
	if hasRoot {
		flags.StringVar(&root, "root", ".", "project root directory")
	}
	switch command {
	case "capture", "compare", "diff", "gate", "contract":
		flags.StringVar(&manifest, "manifest", "migration.json", "manifest path relative to the project root")
	case "mcp":
		flags.BoolVar(&allowExec, "allow-exec", false, "enable capture of trusted manifests (runs commands and writes evidence)")
	}
	switch command {
	case "capture":
		flags.StringVar(&side, "side", "", "capture side (required, baseline or candidate)")
	case "compare", "diff":
		flags.BoolVar(&redact, "redact", false, "redact raw payloads and show shapes and hashes only")
		flags.StringVar(&caseID, "case", "", "filter output to a single case ID")
	case "contract":
		flags.BoolVar(&writeLock, "write", false, "write contract.lock.json for the captured baseline")
		flags.StringVar(&checkSHA, "check", "", "verify current contract matches an expected SHA-256 digest")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stdout, "Usage: go-anything %s", command)
			if !hasRoot {
				fmt.Fprintln(stdout)
			} else {
				fmt.Fprintln(stdout, " [options]")
				flags.SetOutput(stdout)
				flags.PrintDefaults()
			}
			return 0
		}
		return fail(stderr, command, err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, command, fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	if hasRoot && root == "" {
		return fail(stderr, command, errors.New("--root must be a directory path"))
	}

	var result any
	var err error
	status := 0
	switch command {
	case "version":
		_, err = fmt.Fprintln(stdout, currentVersion())
	case "skill":
		_, err = io.WriteString(stdout, skill.Markdown)
	case "mcp":
		err = mcpserver.Run(ctx, root, currentVersion(), allowExec)
	case "inventory":
		result, err = migrate.Inventory(ctx, root)
	case "capture":
		if side != "baseline" && side != "candidate" {
			return fail(stderr, command, errors.New("--side must be baseline or candidate"))
		}
		result, err = migrate.Capture(ctx, root, manifest, side)
	case "compare", "diff", "gate":
		var comparison migrate.Comparison
		comparison, err = migrate.CompareWithOptions(ctx, root, manifest, migrate.CompareOptions{
			IncludeDiffs: true,
			Redact:       redact,
			CaseID:       caseID,
		})
		result = comparison
		if command == "gate" && !comparison.Ready {
			status = 1
		}
	case "contract":
		switch {
		case writeLock && checkSHA != "":
			return fail(stderr, command, errors.New("cannot combine --write and --check"))
		case writeLock:
			result, err = migrate.WriteContract(ctx, root, manifest)
		case checkSHA != "":
			result, err = migrate.CheckContract(ctx, root, manifest, checkSHA)
		default:
			result, err = migrate.ComputeContract(ctx, root, manifest)
		}
	}
	if err != nil {
		return fail(stderr, command, err)
	}
	return writeResult(stdout, stderr, command, result, status)
}

func writeResult(stdout, stderr io.Writer, command string, result any, status int) int {
	if result == nil {
		return status
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return fail(stderr, command, fmt.Errorf("write result: %w", err))
	}
	return status
}

func fail(stderr io.Writer, command string, err error) int {
	if command == "" {
		fmt.Fprintf(stderr, "go-anything: %v\n", err)
	} else {
		fmt.Fprintf(stderr, "go-anything %s: %v\n", command, err)
	}
	return 2
}
