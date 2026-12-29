package reforacle

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Engine interface {
	Name() string
	Version(ctx context.Context) (string, error)
	Dialect() Dialect
	Query(ctx context.Context, sql string) ([]Value, error)
}

type SQLError struct {
	Engine string
	Class  string
	Msg    string
}

func (e *SQLError) Error() string {
	if e.Class != "" {
		return fmt.Sprintf("%s: %s Error: %s", e.Engine, e.Class, e.Msg)
	}
	return e.Engine + ": " + e.Msg
}

func (e *SQLError) Static() bool {
	switch e.Class {
	case "Parser", "Binder", "Catalog":
		return true
	}
	return false
}

type DuckDB struct {
	Bin     string
	Timeout time.Duration
}

var DuckDBPreamble = []string{
	"SET default_null_order = 'nulls_first_on_asc_last_on_desc'",
	"SET threads = 1",
	"SET autoinstall_known_extensions = false",
	"SET autoload_known_extensions = false",
}

var DuckDBDialect = Dialect{
	Name:        "duckdb",
	BlobLiteral: func(h string) string { return "from_hex('" + h + "')" },
	RealLiteral: func(lit string) string { return "CAST(" + lit + " AS DOUBLE)" },
	ValuesAlias: func(n int) string {
		cols := make([]string, n)
		for i := range cols {
			cols[i] = fmt.Sprintf("column%d", i+1)
		}
		return " AS kcook_v(" + strings.Join(cols, ", ") + ")"
	},
}

func (d *DuckDB) Name() string { return "duckdb" }

func (d *DuckDB) Dialect() Dialect { return DuckDBDialect }

func (d *DuckDB) Version(ctx context.Context) (string, error) {
	out, stderr, err := d.run(ctx, "SELECT version() AS t, '' AS s")
	if err != nil {
		return "", fmt.Errorf("duckdb version: %w: %s", err, stderr)
	}
	rows, err := decodeDuckRows(out)
	if err != nil || len(rows) != 1 || rows[0].t == nil {
		return "", fmt.Errorf("duckdb version: unexpected output %q", out)
	}
	return *rows[0].t, nil
}

var duckErrRe = regexp.MustCompile(`^([A-Za-z][A-Za-z ]*?) Error: (.*)$`)

func (d *DuckDB) Query(ctx context.Context, sql string) ([]Value, error) {
	stmt := strings.TrimRight(strings.TrimSpace(sql), ";")
	wrap := func(expr string) string {
		return "WITH kcook_t(v) AS (" + stmt + ") SELECT typeof(v) AS t, " + expr + " AS s FROM kcook_t"
	}
	rows, err := d.query(ctx, wrap("CAST(v AS VARCHAR)"))
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 && rows[0].t != nil {
		typ := *rows[0].t
		var expr string
		switch {
		case typ == "BLOB":
			expr = "hex(v)"
		case strings.HasSuffix(typ, "]") || strings.HasPrefix(typ, "STRUCT") || strings.HasPrefix(typ, "MAP") || strings.HasPrefix(typ, "UNION"):
			expr = "CAST(to_json(v) AS VARCHAR)"
		}
		if expr != "" {
			if rows, err = d.query(ctx, wrap(expr)); err != nil {
				return nil, err
			}
		}
	}
	out := make([]Value, len(rows))
	for i, r := range rows {
		v, err := duckValue(r)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

type duckRow struct{ t, s *string }

func (d *DuckDB) query(ctx context.Context, q string) ([]duckRow, error) {
	out, stderr, err := d.run(ctx, q)
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			first, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
			if m := duckErrRe.FindStringSubmatch(first); m != nil {
				return nil, &SQLError{Engine: "duckdb", Class: m[1], Msg: m[2]}
			}
		}
		return nil, fmt.Errorf("duckdb: %w: %s", err, strings.TrimSpace(stderr))
	}
	return decodeDuckRows(out)
}

func (d *DuckDB) run(ctx context.Context, q string) (stdout []byte, stderr string, err error) {
	to := d.Timeout
	if to == 0 {
		to = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	script := strings.Join(DuckDBPreamble, "; ") + "; " + q + ";"
	cmd := exec.CommandContext(ctx, d.Bin, "-init", "/dev/null", "-json", "-c", script)
	cmd.Env = withoutEnv(os.Environ(), "AI_AGENT")
	cmd.Dir = os.TempDir()
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, se.String(), fmt.Errorf("duckdb: %w", ctx.Err())
	}
	return so.Bytes(), se.String(), err
}

func withoutEnv(env []string, name string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, name+"=") {
			out = append(out, e)
		}
	}
	return out
}

func decodeDuckRows(out []byte) ([]duckRow, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var raw []map[string]*string
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("duckdb: bad JSON output: %w: %q", err, out)
	}
	rows := make([]duckRow, len(raw))
	for i, r := range raw {
		rows[i] = duckRow{t: r["t"], s: r["s"]}
	}
	return rows, nil
}

func duckValue(r duckRow) (Value, error) {
	typ := ""
	if r.t != nil {
		typ = *r.t
	}
	v := Value{Type: typ}
	if r.s == nil {
		v.Class = Null
		return v, nil
	}
	s := *r.s
	v.Raw = s
	switch {
	case typ == "BOOLEAN":
		v.Class, v.I = Integer, big.NewInt(0)
		if s == "true" {
			v.I = big.NewInt(1)
		}
	case strings.HasSuffix(typ, "INT") || typ == "HUGEINT" || typ == "UHUGEINT" || typ == "TINYINT" ||
		typ == "SMALLINT" || typ == "UTINYINT" || typ == "USMALLINT" || typ == "UINTEGER" || typ == "INTEGER":
		i, ok := new(big.Int).SetString(s, 10)
		if !ok {
			return v, fmt.Errorf("duckdb: bad %s %q", typ, s)
		}
		v.Class, v.I = Integer, i
	case typ == "DOUBLE" || typ == "FLOAT" || strings.HasPrefix(typ, "DECIMAL"):
		f, err := parseFloat(s)
		if err != nil {
			return v, fmt.Errorf("duckdb: bad %s %q", typ, s)
		}
		v.Class, v.F = Real, f
	case typ == "BLOB":
		b, err := hex.DecodeString(s)
		if err != nil {
			return v, fmt.Errorf("duckdb: bad blob hex %q", s)
		}
		v.Class, v.B = Blob, b
	default:
		v.Class, v.S = Text, s
	}
	return v, nil
}

type SQLiteRunner interface {
	Query(ctx context.Context, sql string) ([]Value, error)
}

func QuoteSQL(sql string) string {
	return "WITH kcook_t(v) AS (" + strings.TrimRight(strings.TrimSpace(sql), ";") + ") SELECT quote(v) FROM kcook_t"
}

type QuotedRunner func(ctx context.Context, quotedSQL string) ([]string, error)

func (f QuotedRunner) Query(ctx context.Context, sql string) ([]Value, error) {
	rows, err := f(ctx, QuoteSQL(sql))
	if err != nil {
		return nil, err
	}
	out := make([]Value, len(rows))
	for i, r := range rows {
		if out[i], err = ParseQuoted(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type SQLiteShell struct {
	Bin     string
	Timeout time.Duration
}

var sqliteErrRe = regexp.MustCompile(`^(?:Parse |Runtime )?[Ee]rror(?: near line \d+)?: (.*)$`)

func (s SQLiteShell) Query(ctx context.Context, sql string) ([]Value, error) {
	return QuotedRunner(s.quoted).Query(ctx, sql)
}

func (s SQLiteShell) quoted(ctx context.Context, q string) ([]string, error) {
	to := s.Timeout
	if to == 0 {
		to = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Bin, "-init", "/dev/null", "-batch", "-bail", "-json", ":memory:")
	cmd.Stdin = strings.NewReader(q + ";\n")
	cmd.Dir = os.TempDir()
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("sqlite3: %w", ctx.Err())
	}
	if e := strings.TrimSpace(se.String()); e != "" || runErr != nil {
		first, _, _ := strings.Cut(e, "\n")
		if m := sqliteErrRe.FindStringSubmatch(first); m != nil {
			return nil, &SQLError{Engine: "sqlite", Msg: m[1]}
		}
		return nil, fmt.Errorf("sqlite3: %w: %s", runErr, e)
	}
	if len(bytes.TrimSpace(so.Bytes())) == 0 {
		return nil, nil
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(so.Bytes(), &rows); err != nil {
		return nil, fmt.Errorf("sqlite3: bad JSON output: %w: %q", err, so.String())
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) != 1 {
			return nil, fmt.Errorf("sqlite3: row has %d columns, want 1", len(r))
		}
		for _, v := range r {
			var str string
			if len(v) > 0 && v[0] == '"' {
				if err := json.Unmarshal(v, &str); err != nil {
					return nil, err
				}
			} else {
				str = string(v)
			}
			out = append(out, str)
		}
	}
	return out, nil
}

func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the working directory")
		}
		dir = parent
	}
}

func DuckDBBin(root string) (string, bool) {
	return toolBin("KCOOK_DUCKDB_BIN", filepath.Join(root, ".kcook", "tools", "duckdb"))
}

func SQLiteBin(root string) (string, bool) {
	return toolBin("KCOOK_SQLITE_BIN", filepath.Join(root, ".kcook", "bench-oracle", "sqlite3"))
}

func toolBin(env, def string) (string, bool) {
	p := os.Getenv(env)
	if p == "" {
		p = def
	}
	st, err := os.Stat(p)
	return p, err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}
