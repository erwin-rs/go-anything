package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ProbeDBSpec defines a reproducible database schema & state snapshot.
// Supports SQLite (`driver: "sqlite"`), PostgreSQL (`driver: "postgres"`),
// or a custom dump command (`driver: "command"`), optionally running a workload
// command before taking the normalized snapshot.
type ProbeDBSpec struct {
	Driver    string        `json:"driver"` // sqlite | postgres | command
	DSN       string        `json:"dsn,omitempty"`
	Tables    []string      `json:"tables,omitempty"`
	ResetArgv []string      `json:"reset_argv,omitempty"`
	Workload  []string      `json:"workload_argv,omitempty"`
	DumpArgv  []string      `json:"dump_argv,omitempty"`
	Normalize NormalizeSpec `json:"normalize,omitzero"`
	TimeoutMS int           `json:"timeout_ms,omitzero"`
}

// DBTableSnapshot holds normalized schema and sorted rows for one table.
type DBTableSnapshot struct {
	Name   string   `json:"name"`
	Schema string   `json:"schema,omitempty"`
	Count  int      `json:"count"`
	Rows   []string `json:"rows"`
}

// ProbeDBResult is emitted as canonical JSON on stdout so `go-anything capture`
// and `gate` verify database state parity between baseline and Laravel Go.
type ProbeDBResult struct {
	Driver   string            `json:"driver"`
	Workload *int              `json:"workload_exit_code,omitempty"`
	Tables   []DBTableSnapshot `json:"tables"`
	RawDump  string            `json:"raw_dump,omitempty"`
}

var validSQLTableRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// ProbeDB executes optional reset + workload commands and snapshots the
// resulting database schema and rows deterministically.
func ProbeDB(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxManifestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifestBytes {
		return errors.New("probe-db spec exceeds 1 MiB")
	}
	var spec ProbeDBSpec
	if err := decodeStrict(data, &spec); err != nil {
		return fmt.Errorf("probe-db spec: %w", err)
	}
	if err := spec.Normalize.validate(); err != nil {
		return err
	}
	timeout := 30 * time.Second
	if spec.TimeoutMS > 0 {
		timeout = time.Duration(spec.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for _, tbl := range spec.Tables {
		if !validSQLTableRE.MatchString(tbl) {
			return fmt.Errorf("invalid SQL table name %q", tbl)
		}
	}

	if len(spec.ResetArgv) > 0 {
		if _, err := runSimpleCmd(ctx, spec.ResetArgv); err != nil {
			return fmt.Errorf("reset command: %w", err)
		}
	}

	result := ProbeDBResult{Driver: spec.Driver, Tables: []DBTableSnapshot{}}
	if len(spec.Workload) > 0 {
		code, err := runSimpleCmd(ctx, spec.Workload)
		if err != nil {
			return fmt.Errorf("workload command: %w", err)
		}
		result.Workload = new(code)
	}

	switch spec.Driver {
	case "sqlite":
		if strings.TrimSpace(spec.DSN) == "" {
			return errors.New("sqlite driver requires dsn path")
		}
		tables, err := snapshotSQLite(ctx, spec.DSN, spec.Tables, spec.Normalize)
		if err != nil {
			return err
		}
		result.Tables = tables
	case "postgres":
		if strings.TrimSpace(spec.DSN) == "" {
			return errors.New("postgres driver requires dsn connection string")
		}
		tables, err := snapshotPostgres(ctx, spec.DSN, spec.Tables, spec.Normalize)
		if err != nil {
			return err
		}
		result.Tables = tables
	case "command":
		if len(spec.DumpArgv) == 0 {
			return errors.New("command driver requires dump_argv")
		}
		cmd := exec.CommandContext(ctx, spec.DumpArgv[0], spec.DumpArgv[1:]...)
		configureProcessGroup(cmd)
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("dump command: %w", err)
		}
		result.RawDump = string(applyPayloadNormalizer(out, spec.Normalize))
	default:
		return fmt.Errorf("unsupported probe-db driver %q (expected sqlite, postgres, or command)", spec.Driver)
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(encoded))
	return err
}

func runSimpleCmd(ctx context.Context, argv []string) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	configureProcessGroup(cmd)
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if exited, ok := errors.AsType[*exec.ExitError](err); ok && exited.ExitCode() >= 0 {
		return exited.ExitCode(), nil
	}
	return -1, err
}

func snapshotSQLite(ctx context.Context, dbPath string, tables []string, norm NormalizeSpec) ([]DBTableSnapshot, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("sqlite file %q: %w", dbPath, err)
	}
	// Prefer sqlite3 CLI if installed, else fall back to python3/python stdlib sqlite3.
	if sqliteBin, err := exec.LookPath("sqlite3"); err == nil {
		return snapshotSQLiteCLI(ctx, sqliteBin, dbPath, tables, norm)
	}
	for _, py := range []string{"python3", "python"} {
		if pyBin, err := exec.LookPath(py); err == nil {
			if exec.CommandContext(ctx, pyBin, "-c", "import sqlite3").Run() == nil {
				return snapshotSQLitePython(ctx, pyBin, dbPath, tables, norm)
			}
		}
	}
	return nil, errors.New("sqlite snapshot requires sqlite3 or python3 on PATH")
}

func snapshotSQLiteCLI(ctx context.Context, bin, dbPath string, tables []string, norm NormalizeSpec) ([]DBTableSnapshot, error) {
	if len(tables) == 0 {
		out, err := exec.CommandContext(ctx, bin, dbPath,
			"SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name;").Output()
		if err != nil {
			return nil, fmt.Errorf("sqlite3 list tables: %w", err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if t := strings.TrimSpace(line); t != "" {
				tables = append(tables, t)
			}
		}
	}
	snaps := make([]DBTableSnapshot, 0, len(tables))
	for _, tbl := range tables {
		schemaOut, _ := exec.CommandContext(ctx, bin, dbPath,
			fmt.Sprintf("SELECT sql FROM sqlite_master WHERE type='table' AND name='%s';", tbl)).Output()
		rowsOut, err := exec.CommandContext(ctx, bin, "-json", dbPath,
			fmt.Sprintf("SELECT * FROM \"%s\";", tbl)).Output()
		if err != nil {
			return nil, fmt.Errorf("sqlite3 query %s: %w", tbl, err)
		}
		rows := normalizeJSONRows(rowsOut, norm)
		snaps = append(snaps, DBTableSnapshot{
			Name:   tbl,
			Schema: strings.TrimSpace(string(schemaOut)),
			Count:  len(rows),
			Rows:   rows,
		})
	}
	return snaps, nil
}

func snapshotSQLitePython(ctx context.Context, pyBin, dbPath string, tables []string, norm NormalizeSpec) ([]DBTableSnapshot, error) {
	script := `
import json, sqlite3, sys
conn = sqlite3.connect(sys.argv[1])
conn.row_factory = sqlite3.Row
cur = conn.cursor()
want = json.loads(sys.argv[2])
if not want:
    want = [r[0] for r in cur.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")]
out = []
for tbl in want:
    sch = cur.execute("SELECT sql FROM sqlite_master WHERE type='table' AND name=?", (tbl,)).fetchone()
    rows = [dict(r) for r in cur.execute(f'SELECT * FROM "{tbl}"')]
    out.append({"name": tbl, "schema": sch[0] if sch else "", "rows": rows})
print(json.dumps(out))
`
	wantJSON, _ := json.Marshal(tables)
	cmd := exec.CommandContext(ctx, pyBin, "-c", script, dbPath, string(wantJSON))
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("python3 sqlite3 snapshot: %w", err)
	}
	var decoded []struct {
		Name   string `json:"name"`
		Schema string `json:"schema"`
		Rows   []any  `json:"rows"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	snaps := make([]DBTableSnapshot, 0, len(decoded))
	for _, t := range decoded {
		rowsBytes, _ := json.Marshal(t.Rows)
		rows := normalizeJSONRows(rowsBytes, norm)
		snaps = append(snaps, DBTableSnapshot{
			Name:   t.Name,
			Schema: strings.TrimSpace(t.Schema),
			Count:  len(rows),
			Rows:   rows,
		})
	}
	return snaps, nil
}

func snapshotPostgres(ctx context.Context, dsn string, tables []string, norm NormalizeSpec) ([]DBTableSnapshot, error) {
	psql, err := exec.LookPath("psql")
	if err != nil {
		return nil, errors.New("postgres snapshot requires psql on PATH")
	}
	if len(tables) == 0 {
		out, err := exec.CommandContext(ctx, psql, dsn, "-Atc",
			"SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename;").Output()
		if err != nil {
			return nil, fmt.Errorf("psql list tables: %w", err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if t := strings.TrimSpace(line); t != "" {
				tables = append(tables, t)
			}
		}
	}
	snaps := make([]DBTableSnapshot, 0, len(tables))
	for _, tbl := range tables {
		q := fmt.Sprintf(`SELECT COALESCE(json_agg(t), '[]'::json) FROM (SELECT * FROM "%s") t;`, tbl)
		rowsOut, err := exec.CommandContext(ctx, psql, dsn, "-Atc", q).Output()
		if err != nil {
			return nil, fmt.Errorf("psql query %s: %w", tbl, err)
		}
		rows := normalizeJSONRows(rowsOut, norm)
		snaps = append(snaps, DBTableSnapshot{
			Name:  tbl,
			Count: len(rows),
			Rows:  rows,
		})
	}
	return snaps, nil
}

func normalizeJSONRows(raw []byte, norm NormalizeSpec) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []string{}
	}
	var arr []any
	if json.Unmarshal(trimmed, &arr) != nil {
		return []string{}
	}
	rows := make([]string, 0, len(arr))
	rowNorm := norm
	rowNorm.JSONSemantic = true
	for _, item := range arr {
		b, err := json.Marshal(item)
		if err != nil {
			continue
		}
		rows = append(rows, string(applyPayloadNormalizer(b, rowNorm)))
	}
	slices.Sort(rows)
	return rows
}
