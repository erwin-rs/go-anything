package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/erwin-rs/go-anything/internal/migrate"
)

func runAnalyze(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("analyze", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything analyze [--root DIR]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "analyze", err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, "analyze", fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	report, err := migrate.Analyze(ctx, *root)
	if err != nil {
		return fail(stderr, "analyze", err)
	}
	return writeResult(stdout, stderr, "analyze", report, 0)
}

func runObligations(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("obligations", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	plan := flags.String("plan", migrate.DefaultPlan, "app plan path relative to project root")
	syncFlag := flags.Bool("sync", false, "re-scan source, fallback journal, and passing evidence into .go-anything/obligations.json")
	checkFlag := flags.Bool("check", false, "exit 1 if any obligation remains open")
	waiveID := flags.String("waive", "", "human-only: waive one exact obligation ID")
	attestFamily := flags.String("attest", "", "human-only: attest one obligation family")
	bindID := flags.String("bind", "", "bind one obligation ID to an evidence reference")
	evidenceRef := flags.String("evidence", "", "evidence reference for --bind (e.g. unit:notes-api)")
	reason := flags.String("reason", "", "human reason recorded in DECISIONS.md for --waive/--attest/--bind")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything obligations [--sync|--check|--waive ID|--attest FAMILY|--bind ID] [options]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "obligations", err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, "obligations", fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}

	var report migrate.ObligationsReport
	var err error
	switch {
	case *waiveID != "":
		report, err = migrate.WaiveObligation(ctx, *root, *waiveID, *reason)
	case *attestFamily != "":
		report, err = migrate.AttestObligationFamily(ctx, *root, *attestFamily, *reason)
	case *bindID != "":
		report, err = migrate.BindObligation(ctx, *root, *bindID, *evidenceRef, *reason)
	case *syncFlag:
		report, err = migrate.SyncObligations(ctx, *root, *plan)
	default:
		report, err = migrate.CheckObligations(ctx, *root)
	}
	if err != nil {
		return fail(stderr, "obligations", err)
	}
	code := 0
	if *checkFlag && !report.Ready {
		code = 1
	}
	return writeResult(stdout, stderr, "obligations", report, code)
}

func runProbeDB(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("probe-db", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything probe-db < spec.json")
			return 0
		}
		return fail(stderr, "probe-db", err)
	}
	if err := migrate.ProbeDB(ctx, os.Stdin, stdout); err != nil {
		return fail(stderr, "probe-db", err)
	}
	return 0
}

func runProbeBrowser(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flagArgs := args
	var cmdArgs []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			cmdArgs = args[i+1:]
			break
		}
	}
	flags := flag.NewFlagSet("probe-browser", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.ProbeHTTPOptions
	flags.StringVar(&opts.BaseURL, "url", "", "probe an already-running loopback URL")
	flags.StringVar(&opts.PortEnv, "port-env", "", "inject loopback port into env var")
	flags.StringVar(&opts.ReadyPath, "ready", "", "readiness HTTP path (e.g. /up)")
	flags.IntVar(&opts.ReadyTimeoutMS, "ready-timeout", 0, "readiness timeout in ms")
	if err := flags.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything probe-browser [options] [-- <server> [args...]] < pages.json")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "probe-browser", err)
	}
	if err := migrate.ProbeBrowser(ctx, cmdArgs, opts, os.Stdin, stdout, stderr); err != nil {
		return fail(stderr, "probe-browser", err)
	}
	return 0
}

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func runEffects(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flagArgs := args
	var cmdArgs []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			cmdArgs = args[i+1:]
			break
		}
	}
	flags := flag.NewFlagSet("effects", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.EffectsOptions
	var envMappings stringListFlag
	flags.BoolVar(&opts.EnableHTTP, "http", false, "start a local mock HTTP sink and record outbound calls")
	flags.BoolVar(&opts.EnableSMTP, "smtp", false, "start a local mock SMTP sink and record outbound emails")
	flags.StringVar(&opts.WatchDir, "watch-dir", "", "diff filesystem changes inside this directory")
	flags.StringVar(&opts.HTTPReply, "http-reply", "", "canned JSON body returned by the HTTP sink")
	flags.IntVar(&opts.HTTPStatus, "http-status", 200, "canned HTTP status returned by the HTTP sink")
	flags.IntVar(&opts.TimeoutMS, "timeout-ms", 30000, "timeout in milliseconds")
	flags.Var(&envMappings, "effect-env", "map VAR=http|smtp|smtp_host|smtp_port (repeatable)")
	if err := flags.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything effects [--http] [--smtp] [--watch-dir DIR] [--effect-env VAR=KIND] -- <cmd> [args...]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "effects", err)
	}
	opts.EnvMap = make(map[string]string, len(envMappings))
	for _, entry := range envMappings {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			return fail(stderr, "effects", fmt.Errorf("invalid --effect-env %q (expected VAR=KIND)", entry))
		}
		opts.EnvMap[k] = v
	}
	if err := migrate.RunWithEffects(ctx, cmdArgs, opts, os.Stdin, stdout); err != nil {
		return fail(stderr, "effects", err)
	}
	return 0
}

func runRecordTraffic(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("record-traffic", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.TrafficRecordOptions
	flags.StringVar(&opts.Upstream, "upstream", "", "running legacy upstream URL (e.g. http://127.0.0.1:3000)")
	flags.StringVar(&opts.ListenAddr, "listen", "127.0.0.1:0", "local proxy listen address")
	flags.StringVar(&opts.OutFile, "out", ".go-anything/recorded-http.json", "output probe-http sequence file")
	flags.IntVar(&opts.MaxRequests, "max-requests", 0, "stop recording after N requests (0 = until interrupted)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything record-traffic --upstream URL [options]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "record-traffic", err)
	}
	opts.ReadyNotify = stderr
	res, err := migrate.RecordTraffic(ctx, opts)
	if err != nil {
		return fail(stderr, "record-traffic", err)
	}
	return writeResult(stdout, stderr, "record-traffic", res, 0)
}
