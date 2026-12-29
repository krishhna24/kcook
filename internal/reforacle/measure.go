package reforacle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type BenchCase struct {
	Fn          string   `json:"fn"`
	SQL         string   `json:"sql"`
	Expect      []string `json:"expect,omitempty"`
	ExpectError string   `json:"expect_error,omitempty"`
}

func LoadBenchCases(path string) ([]BenchCase, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var suite struct {
		Tasks []struct {
			SQLName string `json:"sql_name"`
			Tests   []struct {
				SQL         string         `json:"sql"`
				Expect      []string       `json:"expect"`
				ExpectError string         `json:"expect_error"`
				Setup       []string       `json:"setup"`
				Limits      map[string]int `json:"limits"`
			} `json:"tests"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(data, &suite); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []BenchCase
	for _, t := range suite.Tasks {
		for _, tc := range t.Tests {
			if len(tc.Setup) > 0 || len(tc.Limits) > 0 {
				continue
			}
			out = append(out, BenchCase{Fn: t.SQLName, SQL: tc.SQL, Expect: tc.Expect, ExpectError: tc.ExpectError})
		}
	}
	return out, nil
}

type FnStats struct {
	Fn            string `json:"fn"`
	Cases         int    `json:"cases"`
	Agree         int    `json:"agree"`
	Allowlisted   int    `json:"disagree_allowlisted"`
	Unexplained   int    `json:"disagree_unexplained"`
	NotComparable int    `json:"not_comparable"`
	Errors        int    `json:"errors"`
}

func (s *FnStats) add(v Verdict) {
	s.Cases++
	switch {
	case v.Kind == Agree:
		s.Agree++
	case v.Kind == Disagree && v.Allowed != nil:
		s.Allowlisted++
	case v.Kind == Disagree:
		s.Unexplained++
	case v.Kind == NotComparable:
		s.NotComparable++
	default:
		s.Errors++
	}
}

func (s FnStats) Comparable() int { return s.Agree + s.Allowlisted + s.Unexplained }

type Report struct {
	Engine           string    `json:"engine"`
	EngineVersion    string    `json:"engine_version"`
	SQLiteVersion    string    `json:"sqlite_version"`
	Funcs            []FnStats `json:"functions"`
	Total            FnStats   `json:"total"`
	FalsePositiveRaw float64   `json:"false_positive_rate_before_allowlist"`
	FalsePositive    float64   `json:"false_positive_rate_after_allowlist"`
	ExpectMismatches []string  `json:"expect_mismatches,omitempty"`
	Naive            *Baseline `json:"naive_baseline,omitempty"`
	Verdicts         []Verdict `json:"verdicts"`
}

type Baseline struct {
	Cases    int     `json:"cases"`
	Disagree int     `json:"disagree"`
	Rejected int     `json:"rejected"`
	Rate     float64 `json:"false_positive_rate"`
}

func MeasureNaive(ctx context.Context, o *Oracle, cases []BenchCase) (*Baseline, error) {
	b := &Baseline{}
	for _, c := range cases {
		nodes, _ := parseSQL(c.SQL)
		p := Plan{Fn: c.Fn, SQL: c.SQL, RefSQL: c.SQL, Mode: ModeValue, Ordered: hasTopLevelOrderBy(nodes)}
		sRows, sErr := o.SQLite.Query(ctx, c.SQL)
		rRows, rErr := o.Ref.Query(ctx, c.SQL)
		for _, err := range []error{sErr, rErr} {
			if err != nil && !isSQLError(err) {
				return nil, err
			}
		}
		b.Cases++
		if v := Judge(p, sRows, sErr, rRows, rErr); v.Kind == Disagree {
			b.Disagree++
			if se, ok := errors.AsType[*SQLError](rErr); ok && se.Static() {
				b.Rejected++
			}
		}
	}
	if b.Cases > 0 {
		b.Rate = float64(b.Disagree) / float64(b.Cases)
	}
	return b, nil
}

func Measure(ctx context.Context, o *Oracle, cases []BenchCase) Report {
	r := Report{Engine: o.Ref.Name()}
	if v, err := o.Ref.Version(ctx); err == nil {
		r.EngineVersion = v
	}
	if rows, err := o.SQLite.Query(ctx, "SELECT sqlite_version()"); err == nil && len(rows) == 1 {
		r.SQLiteVersion = rows[0].S
	}
	byFn := map[string]*FnStats{}
	var order []string
	for _, c := range cases {
		v := o.Compare(ctx, c.Fn, c.SQL)
		r.Verdicts = append(r.Verdicts, v)
		s := byFn[c.Fn]
		if s == nil {
			s = &FnStats{Fn: c.Fn}
			byFn[c.Fn] = s
			order = append(order, c.Fn)
		}
		s.add(v)
		r.Total.add(v)
		if v.Kind != NotComparable && v.Kind != Error {
			if m := expectMismatch(c, v.SQLite); m != "" {
				r.ExpectMismatches = append(r.ExpectMismatches, m)
			}
		}
	}
	r.Total.Fn = "TOTAL"
	for _, fn := range order {
		r.Funcs = append(r.Funcs, *byFn[fn])
	}
	if n := r.Total.Comparable(); n > 0 {
		r.FalsePositiveRaw = float64(r.Total.Allowlisted+r.Total.Unexplained) / float64(n)
		r.FalsePositive = float64(r.Total.Unexplained) / float64(n)
	}
	return r
}

func expectMismatch(c BenchCase, outcome string) string {
	if c.ExpectError != "" {
		if strings.HasPrefix(outcome, "error:") && strings.Contains(outcome, c.ExpectError) {
			return ""
		}
		return fmt.Sprintf("%s: want error %q, sqlite runner gave %s", c.SQL, c.ExpectError, outcome)
	}
	if want := strings.Join(c.Expect, ", "); want != outcome {
		return fmt.Sprintf("%s: want %s, sqlite runner gave %s", c.SQL, want, outcome)
	}
	return ""
}

func (r Report) Markdown() string {
	var b strings.Builder
	b.WriteString("# Reference oracle measurement\n\n")
	fmt.Fprintf(&b, "Reference: %s %s. SQLite under test: %s (the correct, unmasked build).\n\n", r.Engine, r.EngineVersion, r.SQLiteVersion)
	fmt.Fprintf(&b, "Comparable cases: %d of %d. Disagreements before allowlisting: %d (%.1f%%). Unexplained after allowlisting: %d (%.1f%%).\n\n",
		r.Total.Comparable(), r.Total.Cases, r.Total.Allowlisted+r.Total.Unexplained, 100*r.FalsePositiveRaw, r.Total.Unexplained, 100*r.FalsePositive)
	if r.Naive != nil {
		fmt.Fprintf(&b, "Naive baseline (statement run unchanged on the reference, no mapping, no allowlist): %d of %d cases disagree (%.1f%%), %d of them because the reference rejected the statement.\n\n",
			r.Naive.Disagree, r.Naive.Cases, 100*r.Naive.Rate, r.Naive.Rejected)
	}
	b.WriteString("| function | cases | agree | disagree (allowlisted) | disagree (unexplained) | not comparable | error |\n|---|---|---|---|---|---|---|\n")
	rows := slices.Clone(r.Funcs)
	slices.SortStableFunc(rows, func(a, b FnStats) int { return strings.Compare(a.Fn, b.Fn) })
	for _, s := range append(rows, r.Total) {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d |\n", s.Fn, s.Cases, s.Agree, s.Allowlisted, s.Unexplained, s.NotComparable, s.Errors)
	}
	section := func(title string, keep func(Verdict) bool, line func(Verdict) string) {
		var lines []string
		for _, v := range r.Verdicts {
			if keep(v) {
				lines = append(lines, line(v))
			}
		}
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
	}
	code := func(s string) string { return "`" + strings.ReplaceAll(s, "\n", `\n`) + "`" }
	section("Unexplained disagreements", Verdict.Unexplained, func(v Verdict) string {
		return fmt.Sprintf("%s: %s → %s. SQLite %s, reference %s. %s", v.Fn, code(v.SQL), code(v.RefSQL), code(v.SQLite), code(v.Ref), v.Details)
	})
	section("Allowlisted disagreements", func(v Verdict) bool { return v.Kind == Disagree && v.Allowed != nil }, func(v Verdict) string {
		return fmt.Sprintf("%s: %s. SQLite %s, reference %s. [%s] %s", v.Fn, code(v.SQL), code(v.SQLite), code(v.Ref), v.Allowed.ID, v.Allowed.Reason)
	})
	section("Not comparable", func(v Verdict) bool { return v.Kind == NotComparable }, func(v Verdict) string {
		return fmt.Sprintf("%s: %s: %s", v.Fn, code(v.SQL), v.Reason)
	})
	section("Errors", func(v Verdict) bool { return v.Kind == Error }, func(v Verdict) string {
		return fmt.Sprintf("%s: %s: %s", v.Fn, code(v.SQL), v.Details)
	})
	section("Agreements that needed normalization", func(v Verdict) bool { return v.Kind == Agree && len(v.Notes) > 0 }, func(v Verdict) string {
		return fmt.Sprintf("%s: %s (%s)", v.Fn, code(v.SQL), strings.Join(v.Notes, ", "))
	})
	if len(r.ExpectMismatches) > 0 {
		b.WriteString("\n## SQLite runner vs recorded expectations\n\n")
		for _, m := range r.ExpectMismatches {
			b.WriteString("- " + m + "\n")
		}
	}
	return b.String()
}

type MissingToolError struct {
	Tool, Path, Env string
}

func (e *MissingToolError) Error() string {
	return fmt.Sprintf("%s not found at %s (set %s)", e.Tool, e.Path, e.Env)
}

func LocalOracle(root string) (*Oracle, error) {
	duck, ok := DuckDBBin(root)
	if !ok {
		return nil, &MissingToolError{Tool: "DuckDB CLI", Path: duck, Env: "KCOOK_DUCKDB_BIN"}
	}
	sq, ok := SQLiteBin(root)
	if !ok {
		return nil, &MissingToolError{Tool: "sqlite3 shell", Path: sq, Env: "KCOOK_SQLITE_BIN"}
	}
	m, err := LoadMapping(filepath.Join(root, "testdata", "reforacle", "mapping.json"))
	if err != nil {
		return nil, err
	}
	return &Oracle{SQLite: SQLiteShell{Bin: sq}, Ref: &DuckDB{Bin: duck}, Mapping: m}, nil
}

func MeasureSuite(ctx context.Context, o *Oracle, suite string) (*Report, error) {
	cases, err := LoadBenchCases(suite)
	if err != nil {
		return nil, err
	}
	r := Measure(ctx, o, cases)
	if r.Naive, err = MeasureNaive(ctx, o, cases); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r Report) Problems() []string {
	var out []string
	if r.EngineVersion == "" || r.SQLiteVersion == "" {
		out = append(out, fmt.Sprintf("engine versions not detected: duckdb %q, sqlite %q", r.EngineVersion, r.SQLiteVersion))
	}
	for _, m := range r.ExpectMismatches {
		out = append(out, "SQLite runner disagrees with the suite: "+m)
	}
	for _, v := range r.Verdicts {
		switch {
		case v.Unexplained():
			out = append(out, fmt.Sprintf("unexplained disagreement: %s: %s -> %s: sqlite %s, ref %s: %s", v.Fn, v.SQL, v.RefSQL, v.SQLite, v.Ref, v.Details))
		case v.Kind == Error:
			out = append(out, fmt.Sprintf("error: %s: %s: %s", v.Fn, v.SQL, v.Details))
		}
	}
	if r.Total.Comparable() == 0 {
		out = append(out, "no comparable cases")
	}
	return out
}

func (r Report) WriteFiles(dir string) error {
	js, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "measurement.json"), append(js, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "measurement.md"), []byte(r.Markdown()), 0o644)
}
