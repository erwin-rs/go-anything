package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/erwin-rs/go-anything/internal/migrate"
)

const initUsage = `Usage: go-anything init [options]

Initialize an agent-first Go migration workspace powered by Laravel for Go
(DECISIONS.md, MAP.md, GLOSSARY.md, RULES.md, migration/config.json) and
optionally scaffold the target Laravel for Go application via --run-laravel.

Profiles:
  laravel-fullstack (default)  Full-stack web app (Inertia v3 + React + Tailwind v4 + Vite Plus)
  laravel-api                  REST/JSON API & microservice
  laravel-worker               Background queues, cron schedule, durable workflows
  laravel-cli                  Console command application (go.laravel.com/console)
  laravel-package              Reusable laravel.Package Go module
  go-library                   Escape hatch: standalone importable Go 1.27 library
  go-minimal                   Escape hatch: minimal zero-dependency Go binary
`

func runInit(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts migrate.InitOptions
	var listProfiles bool
	flags.StringVar(&opts.Root, "root", ".", "project root directory")
	flags.StringVar(&opts.TargetDir, "target", "go-app", "target Go project directory relative to root")
	flags.StringVar(&opts.Profile, "profile", "laravel-fullstack", "target architecture profile")
	flags.StringVar(&opts.Database, "database", "postgres", "database driver (postgres, sqlite, mysql, none)")
	flags.StringVar(&opts.AppID, "app", "", "application ID (defaults to sanitized directory name)")
	flags.StringVar(&opts.LegacyURL, "legacy-url", "", "legacy upstream URL for Strangler Fig proxy")
	flags.BoolVar(&opts.RunLaravel, "run-laravel", false, "run `laravel new <target> --go` using the installed Laravel CLI")
	flags.BoolVar(&opts.SkipScaffold, "skip-scaffold", false, "create migration workspace files only")
	flags.BoolVar(&listProfiles, "list-profiles", false, "list all supported target architecture profiles as JSON")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, initUsage)
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "init", err)
	}
	if flags.NArg() > 0 {
		return fail(stderr, "init", fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	if listProfiles {
		return writeResult(stdout, stderr, "init", migrate.TargetProfiles, 0)
	}
	result, err := migrate.Init(ctx, opts)
	if err != nil {
		return fail(stderr, "init", err)
	}
	return writeResult(stdout, stderr, "init", result, 0)
}
