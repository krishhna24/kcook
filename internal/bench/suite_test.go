package bench

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	msqlite "modernc.org/sqlite"
)

const suiteDir = "../../testdata/bench"

const oracleDriver = "modernc.org/sqlite v1.64.0"

const cliDriver = "sqlite3 shell built out of tree from workspace/sqlite with `configure --dev` (KCOOK_SQLITE_BIN)"

var oracleOptions = []string{"ENABLE_MATH_FUNCTIONS", "ENABLE_PERCENTILE", "SOUNDEX"}

type testOracle struct {
	Q    Querier
	Info Oracle
	CLI  bool
}

func openOracle(t *testing.T) testOracle {
	t.Helper()
	var o testOracle
	if bin := os.Getenv("KCOOK_SQLITE_BIN"); bin != "" {
		if _, err := os.Stat(bin); err != nil {
			t.Fatalf("KCOOK_SQLITE_BIN: %v", err)
		}
		o = testOracle{Q: CLI{Bin: bin}, Info: Oracle{Driver: cliDriver}, CLI: true}
	} else {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		o = testOracle{Q: moderncQuerier{DBQuerier{db}}, Info: Oracle{Driver: oracleDriver}}
	}
	ctx := context.Background()
	v, id, err := EngineInfo(ctx, o.Q)
	if err != nil {
		t.Fatal(err)
	}
	o.Info.SQLiteVersion, o.Info.SourceID = v, id
	var on, off []string
	for _, opt := range oracleOptions {
		r, err := o.Q.QueryColumn(ctx, "SELECT sqlite_compileoption_used('"+opt+"')")
		if err != nil || len(r) != 1 {
			t.Fatalf("compileoption %s: %v %v", opt, r, err)
		}
		if r[0] == "1" {
			on = append(on, opt)
		} else {
			off = append(off, opt)
		}
	}
	o.Info.Note = fmt.Sprintf("Compile options include %s; not %s.", strings.Join(on, ", "), strings.Join(off, ", "))
	return o
}

type moderncQuerier struct{ DBQuerier }

func (m moderncQuerier) QueryColumnEnv(ctx context.Context, env CaseEnv, query string) (_ []string, err error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	for _, st := range env.Setup {
		if _, err := conn.ExecContext(ctx, st); err != nil {
			return nil, fmt.Errorf("setup %q: %w", st, err)
		}
	}
	for name, v := range env.Limits {
		if _, err := msqlite.Limit(conn, LimitIDs[name], v); err != nil {
			return nil, fmt.Errorf("limit %s: %w", name, err)
		}
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out := []string{}
	for rows.Next() {
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s.String)
	}
	return out, rows.Err()
}

var versionDiffs = map[string]string{
	"SELECT sum(column2) OVER (ORDER BY column1 GROUPS BETWEEN 1 FOLLOWING AND 2 FOLLOWING) FROM (VALUES (3,9223372036854775807),(5,7),(6,7))":                     "3.54.1: integer overflow; 3.55.0 recovers the exact window sum",
	"SELECT sum(column2) OVER (ORDER BY column1 GROUPS BETWEEN 1 FOLLOWING AND 2 FOLLOWING) FROM (VALUES (1,-1),(1,5),(1,9223372036854775804),(1,5),(2,7),(5,-1))": "3.54.1: integer overflow; 3.55.0 recovers the exact window sum",
}

func lacksFunction(err error, names []string) (string, bool) {
	if err == nil {
		return "", false
	}
	m := noSuchFuncRe.FindStringSubmatch(errCore(err))
	if m == nil || !slices.Contains(names, m[1]) {
		return "", false
	}
	return m[1], true
}

var noSuchFuncRe = regexp.MustCompile(`^no such function: (\w+)$`)

func taskNames(tk *Task) []string {
	names := []string{tk.SQLName}
	if tk.Mask != nil {
		names = append(names, tk.Mask.Registrations...)
	}
	return names
}

func suiteFilter() []string {
	v := strings.TrimSpace(os.Getenv("KCOOK_BENCH_SUITES"))
	if v == "" {
		return nil
	}
	var out []string
	for f := range strings.SplitSeq(v, ",") {
		out = append(out, strings.TrimSpace(f))
	}
	return out
}

func srcTree(t *testing.T) string {
	t.Helper()
	d := os.Getenv("KCOOK_SQLITE_SRC")
	if d == "" {
		t.Skip("KCOOK_SQLITE_SRC not set")
	}
	return d
}

var errCoreRe = regexp.MustCompile(`^[^:]*: (.*) \(\d+\)$`)

func errCore(err error) string {
	if ce, ok := errors.AsType[*CLIError](err); ok {
		return ce.Msg
	}
	if m := errCoreRe.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return err.Error()
}

func registrationText(src []byte, r Registration) string {
	return strings.Join(strings.Fields(string(src[r.Span.Start:r.Span.End])), " ")
}

func taskRegistrations(src []byte, names []string) []string {
	var out []string
	for _, n := range names {
		for _, r := range FindRegistrations(src, n) {
			out = append(out, registrationText(src, r))
		}
	}
	return out
}

func TestUpdateSuites(t *testing.T) {
	if os.Getenv("KCOOK_BENCH_UPDATE") != "1" {
		t.Skip("KCOOK_BENCH_UPDATE != 1")
	}
	tree := srcTree(t)
	ora := openOracle(t)
	oracle := ora.Info
	if !ora.CLI {
		t.Logf("KCOOK_SQLITE_BIN not set: expected outputs come from %s (SQLite %s), not from the 3.55.0 tree", oracle.Driver, oracle.SQLiteVersion)
		oracle.Note = "Expected outputs were produced by this build, not by 3.55.0. " + oracle.Note
	}
	only := suiteFilter()
	paths, _ := filepath.Glob(filepath.Join(suiteDir, "*.json"))
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var s Suite
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(p, err)
		}
		if only != nil && !slices.Contains(only, s.Name) {
			continue
		}
		ran := false
		for i := range s.Tasks {
			tk := &s.Tasks[i]
			if tk.Mask != nil {
				src, err := os.ReadFile(filepath.Join(tree, tk.Mask.File))
				if err != nil {
					t.Fatal(err)
				}
				tk.Registration = taskRegistrations(src, tk.Mask.Registrations)
				if tk.Kind == KindMasked {
					st, err := MeasureCallbacks(src, tk.Mask.Callbacks)
					if err != nil {
						t.Fatal(tk.ID, err)
					}
					tk.Stats = &TaskStats{LOC: st.LOC, Deps: st.Deps}
					tk.Difficulty = ClassifyDifficulty(st)
				}
			}
			lacking := ""
			for j := range tk.Tests {
				if _, err := RunCaseOn(context.Background(), ora.Q, tk.Tests[j]); err != nil {
					if name, ok := lacksFunction(err, taskNames(tk)); ok {
						lacking = name
						break
					}
				}
			}
			if lacking != "" {
				if tk.Kind == KindMasked {
					t.Fatalf("%s: oracle %s (SQLite %s) lacks %s", tk.ID, oracle.Driver, oracle.SQLiteVersion, lacking)
				}
				tk.OracleUnavailable = fmt.Sprintf("%s (SQLite %s) lacks %s", oracle.Driver, oracle.SQLiteVersion, lacking)
				for j := range tk.Tests {
					tk.Tests[j].Expect, tk.Tests[j].ExpectError = nil, ""
				}
				continue
			}
			tk.OracleUnavailable = ""
			for j := range tk.Tests {
				tc := &tk.Tests[j]
				ran = true
				got, err := RunCaseOn(context.Background(), ora.Q, *tc)
				if err != nil {
					tc.Expect, tc.ExpectError = nil, errCore(err)
				} else {
					tc.Expect, tc.ExpectError = got, ""
				}
			}
		}
		if ran {
			o := oracle
			s.Oracle = &o
		}
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(&s); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(out.Bytes(), b) {
			t.Logf("unchanged %s", p)
			continue
		}
		if d := os.Getenv("KCOOK_BENCH_OUT"); d != "" {
			p = filepath.Join(d, filepath.Base(p))
		}
		if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("updated %s", p)
	}
}

func loadAll(t *testing.T) map[string]*Suite {
	t.Helper()
	ss, err := LoadSuites(suiteDir)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]*Suite{}
	for _, s := range ss {
		m[s.Name] = s
	}
	for _, n := range []string{"masked", "missing", "contamination"} {
		if m[n] == nil {
			t.Fatalf("suite %s missing", n)
		}
	}
	return m
}

func TestSuitesParseAndAreConsistent(t *testing.T) {
	m := loadAll(t)

	masked := m["masked"].Tasks
	if len(masked) < 28 || len(masked) > 35 {
		t.Errorf("masked suite has %d tasks, want about 30", len(masked))
	}
	buckets := map[Difficulty]int{}
	names := map[string]bool{}
	for _, tk := range masked {
		if tk.Kind != KindMasked {
			t.Errorf("%s: kind %s in masked suite", tk.ID, tk.Kind)
		}
		buckets[tk.Difficulty]++
		for _, r := range tk.Mask.Registrations {
			if names[r] {
				t.Errorf("%s: registration %s masked by two tasks", tk.ID, r)
			}
			names[r] = true
		}
	}
	for _, d := range []Difficulty{Easy, Medium, Hard} {
		if buckets[d] < 5 {
			t.Errorf("only %d %s tasks", buckets[d], d)
		}
	}
	t.Logf("masked buckets: %v", buckets)

	missing := m["missing"].Tasks
	if len(missing) != 17 {
		t.Errorf("missing suite has %d tasks, the paper lists 17", len(missing))
	}
	for _, tk := range missing {
		if len(tk.Unverified) == 0 {
			t.Errorf("%s: semantics are not checked against the source DBMS, so unverified must be set", tk.ID)
		}
	}

	var contam []string
	for _, tk := range m["contamination"].Tasks {
		contam = append(contam, tk.SQLName)
	}
	for _, want := range []string{"unistr", "json_array_insert", "timediff", "median"} {
		if !slices.Contains(contam, want) {
			t.Errorf("contamination suite lacks %s", want)
		}
	}

	for _, s := range m {
		for _, tk := range s.Tasks {
			for _, tc := range tk.Tests {
				if slices.Contains(tc.Expect, "?") {
					t.Errorf("%s: placeholder expectation in %q; run TestUpdateSuites", tk.ID, tc.SQL)
				}
			}
		}
	}
}

func TestSuiteValidateRejects(t *testing.T) {
	good := Task{
		ID: "x", Kind: KindMasked, SQLName: "abs", Category: "math", Difficulty: Easy,
		Mask:  &MaskSpec{File: "src/func.c", Callbacks: []string{"absFunc"}, Registrations: []string{"abs"}},
		Stats: &TaskStats{LOC: 1},
		Tests: []TestCase{{SQL: "SELECT 1", Expect: []string{"1"}}, {SQL: "SELECT 2", Expect: []string{"2"}}, {SQL: "SELECT 3", ExpectError: "x"}},
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("good task rejected: %v", err)
	}
	cases := map[string]func(*Task){
		"too few tests":       func(t *Task) { t.Tests = t.Tests[:2] },
		"bad difficulty":      func(t *Task) { t.Difficulty = "trivial" },
		"difficulty vs stats": func(t *Task) { t.Difficulty = Hard },
		"no expectation":      func(t *Task) { t.Tests[0].Expect = nil },
		"both expectations":   func(t *Task) { t.Tests[0].ExpectError = "boom" },
		"reserved function":   func(t *Task) { t.SQLName = "quote"; t.Mask.Registrations = []string{"quote"} },
		"name not masked":     func(t *Task) { t.SQLName = "sign" },
		"no mask":             func(t *Task) { t.Mask = nil },
		"unknown kind":        func(t *Task) { t.Kind = "other" },
		"unknown limit":       func(t *Task) { t.Tests[0].Limits = map[string]int{"width": 30} },
		"negative limit":      func(t *Task) { t.Tests[0].Limits = map[string]int{"length": -1} },
		"dot-command setup":   func(t *Task) { t.Tests[0].Setup = []string{".limit length 30"} },
	}
	for name, mut := range cases {
		tk := good
		tk.Tests = slices.Clone(good.Tests)
		m := *good.Mask
		tk.Mask = &m
		mut(&tk)
		if tk.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	s := Suite{Name: "s", Tasks: []Task{good, good}}
	if s.Validate() == nil {
		t.Error("duplicate ids accepted")
	}
}

func TestExpectedOutputsReproduce(t *testing.T) {
	ora := openOracle(t)
	oracle := ora.Info
	if !ora.CLI {
		t.Logf("KCOOK_SQLITE_BIN not set: checking with the fallback %s (SQLite %s)", oracle.Driver, oracle.SQLiteVersion)
	}
	n, skipped := 0, 0
	for _, s := range loadAll(t) {
		relaxed := false
		if s.Oracle != nil && s.Oracle.SQLiteVersion != oracle.SQLiteVersion {
			relaxed = true
			t.Logf("%s: expectations from SQLite %s, oracle is %s: skipping cases that differ only by version", s.Name, s.Oracle.SQLiteVersion, oracle.SQLiteVersion)
		} else if s.Oracle != nil && s.Oracle.SourceID != oracle.SourceID {
			t.Logf("%s: same version %s but source id differs (%s vs %s)", s.Name, oracle.SQLiteVersion, s.Oracle.SourceID, oracle.SourceID)
		}
		for _, tk := range s.Tasks {
			if tk.OracleUnavailable != "" {
				continue
			}
			for _, tc := range tk.Tests {
				r := CheckCaseOn(context.Background(), ora.Q, tc)
				if !r.Pass && relaxed {
					if why, ok := versionDiffs[tc.SQL]; ok {
						skipped++
						t.Logf("SKIP %s: %s: differs between SQLite %s and %s (%s): %s", tk.ID, tc.SQL, s.Oracle.SQLiteVersion, oracle.SQLiteVersion, why, r.Err)
						continue
					}
					if _, err := RunCaseOn(context.Background(), ora.Q, tc); err != nil {
						if name, ok := lacksFunction(err, taskNames(&tk)); ok {
							skipped++
							t.Logf("SKIP %s: %s: oracle SQLite %s lacks %s", tk.ID, tc.SQL, oracle.SQLiteVersion, name)
							continue
						}
					}
				}
				n++
				if !r.Pass {
					t.Errorf("%s: %s: %s", tk.ID, tc.SQL, r.Err)
				}
			}
		}
	}
	t.Logf("oracle %s (%s): %d cases reproduced, %d skipped as version differences", oracle.SQLiteVersion, oracle.Driver, n, skipped)
}

func TestCaseEnv(t *testing.T) {
	ora := openOracle(t)
	ctx := context.Background()
	cases := []TestCase{
		{SQL: "SELECT octet_length('abc')", Setup: []string{"PRAGMA encoding='UTF-16le'"}, Expect: []string{"6"}},
		{SQL: "SELECT x FROM t", Setup: []string{"CREATE TABLE t(x)", "INSERT INTO t VALUES(7)", "SELECT 'discarded'"}, Expect: []string{"7"}},
		{
			SQL: "SELECT octet_length(x) FROM t", Setup: []string{"CREATE TABLE t(x)", "INSERT INTO t VALUES('" + strings.Repeat("a", 31) + "')"},
			Limits: map[string]int{"length": 30}, ExpectError: "string or blob too big",
		},
		{SQL: "SELECT octet_length('abc')", Expect: []string{"3"}},
	}
	for _, tc := range cases {
		if r := CheckCaseOn(ctx, ora.Q, tc); !r.Pass {
			t.Errorf("%s: %s", tc.SQL, r.Err)
		}
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := RunCase(ctx, db, cases[0]); !errors.Is(err, ErrNoEnv) {
		t.Errorf("plain DBQuerier ran a setup case: %v", err)
	}
}

func TestFallbackLacksPercentile(t *testing.T) {
	ora := openOracle(t)
	_, err := ora.Q.QueryColumn(context.Background(), CanonicalSQL("SELECT median(1)"))
	name, ok := lacksFunction(err, []string{"median"})
	if ora.CLI {
		if err != nil {
			t.Errorf("shell oracle should have median: %v", err)
		}
		return
	}
	if !ok || name != "median" {
		t.Errorf("modernc: got err %v; want no such function: median", err)
	}
}

func TestCLIOracle(t *testing.T) {
	bin := os.Getenv("KCOOK_SQLITE_BIN")
	if bin == "" {
		t.Skip("KCOOK_SQLITE_BIN not set")
	}
	q := CLI{Bin: bin}
	ctx := context.Background()
	cases := []TestCase{
		{SQL: "SELECT 'a' || char(10) || '\"b''c'", Expect: []string{"'a\n\"b''c'"}},
		{SQL: "SELECT x'00ff'", Expect: []string{"X'00FF'"}},
		{SQL: "SELECT NULL", Expect: []string{"NULL"}},
		{SQL: "SELECT 0.1 + 0.2", Expect: []string{"0.30000000000000004"}},
		{SQL: "SELECT 'é' || char(9731)", Expect: []string{"'é☃'"}},
		{SQL: "SELECT 1 WHERE 0", Expect: []string{}},
		{SQL: "SELECT value FROM json_each('[1,2,3]')", Expect: []string{"1", "2", "3"}},
		{SQL: "SELECT abs(-9223372036854775808)", ExpectError: "integer overflow"},
	}
	for _, tc := range cases {
		if tc.Expect != nil && len(tc.Expect) == 0 {
			got, err := RunCaseOn(ctx, q, tc)
			if err != nil || len(got) != 0 {
				t.Errorf("%s: got %v %v, want no rows", tc.SQL, got, err)
			}
			continue
		}
		if r := CheckCaseOn(ctx, q, tc); !r.Pass {
			t.Errorf("%s: %s", tc.SQL, r.Err)
		}
	}
	_, err := RunCaseOn(ctx, q, TestCase{SQL: "SELECT kcook_nosuch(1)"})
	if got := errCore(err); got != "no such function: kcook_nosuch" {
		t.Errorf("error message %q, want SQLite's own text", got)
	}
	_, err = RunCaseOn(ctx, q, TestCase{SQL: "SELECT 1, 2"})
	if err == nil {
		t.Error("two-column statement accepted")
	}
}

func TestAgainstSourceTree(t *testing.T) {
	tree := srcTree(t)
	m := loadAll(t)
	ver, err := os.ReadFile(filepath.Join(tree, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range m {
		if s.SourceVersion != strings.TrimSpace(string(ver)) {
			t.Errorf("%s targets %s, tree is %s", s.Name, s.SourceVersion, strings.TrimSpace(string(ver)))
		}
	}
	read := func(f string) []byte {
		b, err := os.ReadFile(filepath.Join(tree, f))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, kind := range []string{"masked", "contamination"} {
		for _, tk := range m[kind].Tasks {
			src := read(tk.Mask.File)
			for _, cb := range tk.Mask.Callbacks {
				if _, err := FindFunc(src, cb); err != nil {
					t.Errorf("%s: %v", tk.ID, err)
				}
			}
			if got := taskRegistrations(src, tk.Mask.Registrations); !slices.Equal(got, tk.Registration) {
				t.Errorf("%s: registration lines changed:\n got %q\nwant %q", tk.ID, got, tk.Registration)
			}
			res, err := Mask(*tk.Mask, src, MaskRemove)
			if err != nil {
				t.Errorf("%s: %v", tk.ID, err)
				continue
			}
			if d := Dangling(res.Masked, tk.Mask.Callbacks); len(d) > 0 {
				t.Errorf("%s: masking leaves references to %v", tk.ID, d)
			}
			for _, r := range tk.Mask.Registrations {
				if len(FindRegistrations(res.Masked, r)) > 0 {
					t.Errorf("%s: %s still registered after masking", tk.ID, r)
				}
			}
			if tk.Kind == KindMasked {
				st, err := MeasureCallbacks(src, tk.Mask.Callbacks)
				if err != nil {
					t.Fatal(err)
				}
				if st.LOC != tk.Stats.LOC || !slices.Equal(st.Deps, tk.Stats.Deps) {
					t.Errorf("%s: stats changed: measured %d %v, recorded %d %v", tk.ID, st.LOC, st.Deps, tk.Stats.LOC, tk.Stats.Deps)
				}
				if d := ClassifyDifficulty(st); d != tk.Difficulty {
					t.Errorf("%s: rule says %s, file says %s", tk.ID, d, tk.Difficulty)
				}
			}
		}
	}
	var all []Registration
	for _, f := range []string{"src/func.c", "src/date.c", "src/json.c"} {
		all = append(all, AllRegistrations(read(f))...)
	}
	for _, tk := range m["missing"].Tasks {
		for _, r := range all {
			if r.SQLName == tk.SQLName {
				t.Errorf("%s: %s is registered in the tree (%s)", tk.ID, tk.SQLName, r.Macro)
			}
		}
	}
}
