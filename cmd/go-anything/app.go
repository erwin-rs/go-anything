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
	case "status", "capture", "gate", "verify":
	default:
		return fail(stderr, "app", fmt.Errorf("unknown command %q", name))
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

const httpProbeUsage = `Usage: go-anything probe-http -- <server> [args...]

Read a JSON request sequence from stdin. The trusted server must bind
127.0.0.1 and print its ephemeral port on the first line of stdout.
Print response observations with status, selected headers, and Base64 body.
`

func runHTTPProbe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		_, _ = io.WriteString(stdout, httpProbeUsage)
		return 0
	}
	if args[0] != "--" || len(args) < 2 {
		return fail(stderr, "probe-http", errors.New("expected a server command after --"))
	}
	if err := migrate.ProbeHTTP(ctx, args[1:], os.Stdin, stdout, stderr); err != nil {
		return fail(stderr, "probe-http", err)
	}
	return 0
}
