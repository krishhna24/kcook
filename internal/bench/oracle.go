package bench

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

type CaseResult struct {
	SQL  string   `json:"sql"`
	Pass bool     `json:"pass"`
	Got  []string `json:"got,omitempty"`
	Err  string   `json:"err,omitempty"`
}

type Querier interface {
	QueryColumn(ctx context.Context, query string) ([]string, error)
}

type CaseEnv struct {
	Setup  []string
	Limits map[string]int
}

type EnvQuerier interface {
	Querier
	QueryColumnEnv(ctx context.Context, env CaseEnv, query string) ([]string, error)
}

type DBQuerier struct{ DB *sql.DB }

func (q DBQuerier) QueryColumn(ctx context.Context, query string) ([]string, error) {
	rows, err := q.DB.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for rows.Next() {
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		out = append(out, s.String)
	}
	return out, errors.Join(rows.Err(), rows.Close())
}

type CLI struct {
	Bin     string
	Timeout time.Duration
}

type CLIError struct {
	Msg    string
	Stderr string
}

func (e *CLIError) Error() string { return e.Msg }

var cliErrRe = regexp.MustCompile(`^(?:Parse |Runtime )?[Ee]rror(?: near line \d+)?: (.*)$`)

func (c CLI) QueryColumn(ctx context.Context, query string) ([]string, error) {
	return c.QueryColumnEnv(ctx, CaseEnv{}, query)
}

func (c CLI) QueryColumnEnv(ctx context.Context, env CaseEnv, query string) ([]string, error) {
	var script strings.Builder
	if len(env.Setup) > 0 || len(env.Limits) > 0 {
		script.WriteString(".output /dev/null\n")
		for _, st := range env.Setup {
			script.WriteString(strings.TrimRight(strings.TrimSpace(st), ";") + ";\n")
		}
		for _, n := range slices.Sorted(maps.Keys(env.Limits)) {
			fmt.Fprintf(&script, ".limit %s %d\n", n, env.Limits[n])
		}
		script.WriteString(".output\n")
	}
	script.WriteString(strings.TrimRight(strings.TrimSpace(query), ";") + ";\n")
	to := c.Timeout
	if to == 0 {
		to = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, "-init", "/dev/null", "-batch", "-bail", "-json", ":memory:")
	cmd.Stdin = strings.NewReader(script.String())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("sqlite3 shell: %w", ctx.Err())
	}
	if se := strings.TrimSpace(stderr.String()); se != "" || runErr != nil {
		first, _, _ := strings.Cut(se, "\n")
		if m := cliErrRe.FindStringSubmatch(first); m != nil {
			return nil, &CLIError{Msg: m[1], Stderr: se}
		}
		if _, exited := errors.AsType[*exec.ExitError](runErr); runErr != nil && !exited {
			return nil, fmt.Errorf("sqlite3 shell: %w", runErr)
		}
		return nil, fmt.Errorf("sqlite3 shell: %w: %s", runErr, se)
	}
	out := []string{}
	if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
		return out, nil
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil {
		return nil, fmt.Errorf("sqlite3 shell: bad JSON output: %w: %q", err, stdout.String())
	}
	for _, r := range rows {
		if len(r) != 1 {
			return nil, fmt.Errorf("sqlite3 shell: row has %d columns, want 1", len(r))
		}
		for _, v := range r {
			var s string
			switch {
			case string(v) == "null":
				return nil, errors.New("sqlite3 shell: NULL where text was expected")
			case len(v) > 0 && v[0] == '"':
				if err := json.Unmarshal(v, &s); err != nil {
					return nil, fmt.Errorf("sqlite3 shell: bad JSON string %s: %w", v, err)
				}
			default:
				s = string(v)
			}
			out = append(out, s)
		}
	}
	return out, nil
}

func RunCaseOn(ctx context.Context, q Querier, tc TestCase) ([]string, error) {
	if tc.HasEnv() {
		eq, ok := q.(EnvQuerier)
		if !ok {
			return nil, fmt.Errorf("%w (%T)", ErrNoEnv, q)
		}
		return eq.QueryColumnEnv(ctx, CaseEnv{Setup: tc.Setup, Limits: tc.Limits}, CanonicalSQL(tc.SQL))
	}
	return q.QueryColumn(ctx, CanonicalSQL(tc.SQL))
}

var ErrNoEnv = errors.New("bench: case needs setup/limits but the querier cannot provide them")

func RunCase(ctx context.Context, db *sql.DB, tc TestCase) ([]string, error) {
	return RunCaseOn(ctx, DBQuerier{db}, tc)
}

func CheckCaseOn(ctx context.Context, q Querier, tc TestCase) CaseResult {
	got, err := RunCaseOn(ctx, q, tc)
	r := CaseResult{SQL: tc.SQL, Got: got}
	switch {
	case tc.ExpectError != "" && err == nil:
		r.Err = fmt.Sprintf("expected error containing %q, got rows %v", tc.ExpectError, got)
	case tc.ExpectError != "" && !strings.Contains(err.Error(), tc.ExpectError):
		r.Err = fmt.Sprintf("expected error containing %q, got %v", tc.ExpectError, err)
	case tc.ExpectError != "":
		r.Pass = true
	case err != nil:
		r.Err = err.Error()
	case !slices.Equal(got, tc.Expect):
		r.Err = fmt.Sprintf("got %v, want %v", got, tc.Expect)
	default:
		r.Pass = true
	}
	return r
}

func EngineInfo(ctx context.Context, q Querier) (version, sourceID string, err error) {
	v, err := q.QueryColumn(ctx, "SELECT sqlite_version()")
	if err != nil {
		return "", "", err
	}
	s, err := q.QueryColumn(ctx, "SELECT sqlite_source_id()")
	if err != nil {
		return "", "", err
	}
	if len(v) != 1 || len(s) != 1 {
		return "", "", fmt.Errorf("unexpected version rows %v %v", v, s)
	}
	return v[0], s[0], nil
}
