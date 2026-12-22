package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/erwin-rs/go-anything/skills/go-anything"
)

func runExplain(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		return fail(stderr, "explain", errors.New("expected at most one topic name"))
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, "Usage: go-anything explain <topic>")
		fmt.Fprintln(stdout, "\nAvailable topics:")
		for _, t := range skill.Topics() {
			fmt.Fprintf(stdout, "  %s\n", t)
		}
		return 0
	}
	content, err := skill.Topic(args[0])
	if err != nil {
		return fail(stderr, "explain", err)
	}
	_, _ = io.WriteString(stdout, content)
	return 0
}

func runNext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("next", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	plan := flags.String("plan", migrate.DefaultPlan, "app plan path relative to root")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything next [--root DIR] [--plan migration-app.json]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "next", err)
	}
	step, err := migrate.Next(ctx, *root, *plan)
	if err != nil {
		return fail(stderr, "next", err)
	}
	return writeResult(stdout, stderr, "next", step, 0)
}

func runRules(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("rules", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	add := flags.String("add", "", "append a one-sentence behavioral rule to migration/RULES.md")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything rules [--root DIR] [--add \"<rule>\"]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "rules", err)
	}
	var res migrate.RulesResult
	var err error
	if *add != "" {
		res, err = migrate.AddRule(*root, *add)
	} else {
		res, err = migrate.ListRules(*root)
	}
	if err != nil {
		return fail(stderr, "rules", err)
	}
	return writeResult(stdout, stderr, "rules", res, 0)
}

func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything doctor [--root DIR]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "doctor", err)
	}
	report := migrate.Doctor(ctx, *root)
	code := 0
	if !report.Ready {
		code = 1
	}
	return writeResult(stdout, stderr, "doctor", report, code)
}

func runSetup(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	global := flags.Bool("global", false, "install skill into ~/.agents/skills/go-anything instead of project .agents/skills/")
	dryRun := flags.Bool("dry-run", false, "print target paths and MCP snippets without writing files")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything setup [--root DIR] [--global] [--dry-run]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "setup", err)
	}
	res, err := migrate.Setup(*root, *global, *dryRun)
	if err != nil {
		return fail(stderr, "setup", err)
	}
	return writeResult(stdout, stderr, "setup", res, 0)
}

func runFuzz(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fuzz", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	traps := flags.Bool("traps", true, "emit deterministic cross-language semantic traps")
	httpPath := flags.String("http-path", "", "emit a probe-http JSON sequence of HTTP traps targeting this path")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything fuzz [--traps] [--http-path /api/items]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "fuzz", err)
	}
	if *httpPath != "" {
		seq, err := migrate.TrapHTTPSequence(*httpPath)
		if err != nil {
			return fail(stderr, "fuzz", err)
		}
		_, _ = fmt.Fprintln(stdout, seq)
		return 0
	}
	_ = traps
	return writeResult(stdout, stderr, "fuzz", migrate.TrapSuite(), 0)
}

func runBench(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	manifest := flags.String("manifest", "migration.json", "manifest path relative to root")
	iterations := flags.Int("iterations", 5, "timed runs per side after 1 warmup run (1..100)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything bench [--root DIR] [--manifest migration.json] [--iterations N]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "bench", err)
	}
	report, err := migrate.Benchmark(ctx, *root, *manifest, *iterations)
	if err != nil {
		return fail(stderr, "bench", err)
	}
	return writeResult(stdout, stderr, "bench", report, 0)
}

func runReport(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "project root directory")
	plan := flags.String("plan", migrate.DefaultPlan, "app plan path relative to root")
	outFile := flags.String("out", "", "optional file path to write the Markdown report")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: go-anything report [--root DIR] [--plan migration-app.json] [--out migration/REPORT.md]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		return fail(stderr, "report", err)
	}
	md, err := migrate.GenerateReport(ctx, *root, *plan)
	if err != nil {
		return fail(stderr, "report", err)
	}
	if *outFile != "" {
		if err := os.MkdirAll(filepath.Dir(*outFile), 0o755); err != nil {
			return fail(stderr, "report", err)
		}
		if err := os.WriteFile(*outFile, []byte(md), 0o644); err != nil {
			return fail(stderr, "report", err)
		}
	}
	_, _ = io.WriteString(stdout, md)
	return 0
}
