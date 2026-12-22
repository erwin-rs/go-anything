package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/erwin-rs/go-anything/internal/migrate"
)

const appUsage = `Usage: go-anything app <command> [options]

Commands:
  status  Show each unit, integration, and the next unfinished unit.
  capture Capture one side of all units and the integration manifest.
  gate    Require current matching evidence for every unit and integration.
  verify  Capture both sides again and run the whole-application gate.
  lift    Verify 0% fallback & 0 blockers, run Go checks, emit laraveltest suite, and write cutover.sh.

Each command accepts --root and --plan (default migration-app.json).
`

func runApp(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		_, _ = io.WriteString(stdout, appUsage)
		return 0
	}
	name := args[0]
	command := "app " + name
	switch name {
	case "status", "capture", "gate", "verify", "lift":
	default:
		return fail(stderr, "app", fmt.Errorf("unknown command %q", name))
	}
	if name == "lift" {
		return runAppLift(ctx, args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	plan := flags.String("plan", migrate.DefaultPlan, "app plan path relative to the project root")
	var side string
	if name == "capture" {
		flags.StringVar(&side, "side", "", "capture side (required, baseline or candidate)")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stdout, "Usage: go-anything %s [options]\n", command)
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, command, err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, command, fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	if *root == "" || *plan == "" {
		return fail(stderr, command, errors.New("--root and --plan must be nonempty paths"))
	}
	if name == "capture" {
		capture, err := migrate.CaptureApp(ctx, *root, *plan, side)
		if err != nil {
			return fail(stderr, command, err)
		}
		return writeResult(stdout, stderr, command, capture, 0)
	}

	check := migrate.InspectApp
	if name == "verify" {
		check = migrate.VerifyApp
	}
	result, err := check(ctx, *root, *plan)
	if err != nil {
		return fail(stderr, command, err)
	}
	code := 0
	if name != "status" {
		code = result.ExitCode()
	}
	return writeResult(stdout, stderr, command, result, code)
}

func runAppLift(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("app lift", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.LiftOptions
	flags.StringVar(&opts.Root, "root", ".", "project root directory")
	flags.StringVar(&opts.Plan, "plan", migrate.DefaultPlan, "app plan path relative to project root")
	flags.StringVar(&opts.TargetDir, "target", "", "target Go/Laravel Go directory relative to root")
	flags.BoolVar(&opts.EmitTests, "emit-tests", false, "generate permanent laraveltest parity tests from verified HTTP cases")
	flags.BoolVar(&opts.WriteCutover, "write-cutover", false, "generate interactive migration/cutover.sh script")
	flags.BoolVar(&opts.AllowFallbacks, "allow-fallbacks", false, "allow lift even if fallback-journal.jsonl is non-empty")
	flags.BoolVar(&opts.SkipGoChecks, "skip-go-checks", false, "skip running gofmt/go vet/go test -race in target dir")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything app lift [options]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "app lift", err)
	}
	report, err := migrate.LiftApp(ctx, opts)
	if err != nil {
		return fail(stderr, "app lift", err)
	}
	code := 0
	if !report.Ready {
		code = 1
	}
	return writeResult(stdout, stderr, "app lift", report, code)
}

const httpProbeUsage = `Usage: go-anything probe-http [options] [-- <server> [args...]]

Read a JSON request sequence from stdin. Supports standard loopback servers
(PORT/SERVER_PORT injection via --port-env/--ready, {port} argv replacement,
external loopback --url, or legacy stdout-port handshake).
Print response observations with status, selected headers, and Base64 body (or
body_sha256 for large assets).
`

func runHTTPProbe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		_, _ = io.WriteString(stdout, httpProbeUsage)
		return 0
	}
	flagArgs := args
	var cmdArgs []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			cmdArgs = args[i+1:]
			break
		}
	}

	flags := flag.NewFlagSet("probe-http", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.ProbeHTTPOptions
	flags.StringVar(&opts.BaseURL, "url", "", "probe an already-running loopback server URL")
	flags.StringVar(&opts.PortEnv, "port-env", "", "inject an allocated loopback port into this env var (plus PORT and SERVER_PORT)")
	flags.StringVar(&opts.ReadyPath, "ready", "", "poll this HTTP path until the server is ready (e.g. /up)")
	flags.IntVar(&opts.ReadyTimeoutMS, "ready-timeout", 0, "readiness timeout in milliseconds (default 10000)")
	flags.IntVar(&opts.MaxBodyBytes, "max-body", 0, "maximum cumulative response body bytes across the sequence")
	flags.IntVar(&opts.HashOverBytes, "hash-over", 0, "record body_sha256 instead of raw bytes when a response body exceeds this size")
	if err := flags.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, httpProbeUsage)
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "probe-http", err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, "probe-http", errors.New("expected a server command after --"))
	}
	if opts.BaseURL == "" && len(cmdArgs) == 0 {
		return fail(stderr, "probe-http", errors.New("expected a server command after -- or --url"))
	}
	if err := migrate.ProbeHTTPWithOptions(ctx, cmdArgs, opts, os.Stdin, stdout, stderr); err != nil {
		return fail(stderr, "probe-http", err)
	}
	return 0
}
