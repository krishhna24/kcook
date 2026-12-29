package reforacle

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadTestMapping(t *testing.T) (*Mapping, string) {
	t.Helper()
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadMapping(filepath.Join(root, "testdata", "reforacle", "mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	return m, root
}

func TestTokenizeRoundTrip(t *testing.T) {
	for _, s := range []string{
		"SELECT abs(-5)",
		"SELECT 'it''s', x'00ff', \"q\"\"id\", [b], `c` -- comment\n/* c2 */ FROM t",
		"SELECT '{\"a\":\"x\"}' ->> 'a', 1.5e3, .5, 0x1F, a||b, a<>b",
		"SELECT json_quote('line\nbreak')",
		"SELECT 'é😀'",
	} {
		toks, err := tokenize(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		var b strings.Builder
		for _, tk := range toks {
			b.WriteString(tk.text)
		}
		if b.String() != s {
			t.Errorf("round trip: got %q, want %q", b.String(), s)
		}
	}
	if _, err := tokenize("SELECT 'open"); err == nil {
		t.Error("unterminated string accepted")
	}
}

func TestParseCalls(t *testing.T) {
	nodes, err := parseSQL("SELECT count(*) FILTER (WHERE x > 0) OVER (ORDER BY f(y)) , max(a, g(b, 2)) FROM (VALUES (1),(2)) WHERE CAST(z AS INT) IN (1, 2)")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	var nargs []int
	var windowed []bool
	walkCalls(nodes, func(c *call) {
		names = append(names, c.name)
		nargs = append(nargs, len(c.args))
		windowed = append(windowed, len(c.window) > 0)
	})
	if want := []string{"count", "f", "max", "g"}; !slices.Equal(names, want) {
		t.Errorf("calls %v, want %v", names, want)
	}
	if want := []int{1, 1, 2, 2}; !slices.Equal(nargs, want) {
		t.Errorf("arg counts %v, want %v", nargs, want)
	}
	if !windowed[0] || windowed[2] {
		t.Errorf("window detection %v", windowed)
	}
	if hasTopLevelOrderBy(nodes) {
		t.Error("ORDER BY inside OVER counted as top level")
	}
	n2, _ := parseSQL("SELECT x FROM t ORDER BY x")
	if !hasTopLevelOrderBy(n2) {
		t.Error("top-level ORDER BY missed")
	}
	n3, _ := parseSQL("SELECT char()")
	walkCalls(n3, func(c *call) {
		if len(c.args) != 0 {
			t.Errorf("char(): %d args", len(c.args))
		}
	})
	if _, err := parseSQL("SELECT f(1"); err == nil {
		t.Error("unbalanced call accepted")
	}
}

func TestClassifyArg(t *testing.T) {
	for in, want := range map[string]string{
		"NULL": "null", "42": "int", "-5": "int", "2.5": "real", "-2.5": "real",
		"9223372036854775808": "real", "-9223372036854775808": "int",
		"'abc'": "text", "x'00ff'": "blob", "column1": "expr", "1 + 2": "expr", "TRUE": "int",
	} {
		nodes, _ := parseSQL(in)
		if got := classifyArg(nodes).kind; got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
	nodes, _ := parseSQL("'-7'")
	if a := classifyArg(nodes); !a.numtext {
		t.Error("'-7' should be numeric text")
	}
	nodes, _ = parseSQL("'abc'")
	if a := classifyArg(nodes); a.numtext {
		t.Error("'abc' is not numeric text")
	}
	for lit, want := range map[string]bool{
		"2.5": true, "1.5": true, "0.1": true, "100.0": true,
		"1e20": false, "0.00001": false, "1234567890123456.0": false, "0.1234567890123456": false,
	} {
		if got := isReal15(lit); got != want {
			t.Errorf("isReal15(%s) = %v, want %v", lit, got, want)
		}
	}
}

func TestMatchers(t *testing.T) {
	for s, want := range map[string]bool{
		"2024-02-29 12:34:56": true, "1970-01-01": true, "2024-01-01 00:00:00.750": true, "2024-01-01 12:00": true,
		"2024-02-30": false, "2023-02-29": false, "2024-1-1": false, "0999-01-01": false,
		"2024-01-01T00:00:00": false, "2024-01-01 00:00:00.1234": false, "now": false,
	} {
		if got := isISODatetime(s); got != want {
			t.Errorf("isISODatetime(%q) = %v, want %v", s, got, want)
		}
	}
	nd := builtinMatchers["no_digits"]
	for s, want := range map[string]bool{"garbage": true, "not a date": true, "now": false, "epoch": false, "x1": false, "": false} {
		if got := nd(s); got != want {
			t.Errorf("no_digits(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestStrftimeTranslation(t *testing.T) {
	m, _ := loadTestMapping(t)
	got, err := translateStrftime(m.StrftimeSpecs, "%Y-%m-%d %H:%M:%f 100%%")
	if err != nil || got != "%Y-%m-%d %H:%M:%S.%g 100%%" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, f := range []string{"%s", "%e", "%J", "%Q", "abc%"} {
		if _, err := translateStrftime(m.StrftimeSpecs, f); err == nil {
			t.Errorf("%s: expected not comparable", f)
		}
	}
}

func TestMappingCoversMasked(t *testing.T) {
	m, root := loadTestMapping(t)
	cases, err := LoadBenchCases(filepath.Join(root, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		if m.Groups[c.Fn] == nil {
			t.Errorf("no group for task function %s", c.Fn)
		}
		p := m.Translate(c.Fn, c.SQL, DuckDBDialect)
		for _, n := range p.Calls {
			if m.Functions[n] == nil {
				t.Errorf("%s: no mapping for called function %s", c.SQL, n)
			}
		}
		if p.NotComparable == "" && p.RefSQL == "" {
			t.Errorf("%s: neither translated nor not comparable", c.SQL)
		}
		if p.NotComparable == "" && !validModes[p.Mode] {
			t.Errorf("%s: bad mode %q", c.SQL, p.Mode)
		}
	}
}

func TestTranslate(t *testing.T) {
	m, _ := loadTestMapping(t)
	for _, c := range []struct {
		fn, sql, want, mode string
	}{
		{"abs", "SELECT abs(-2.5)", "SELECT abs(-CAST(2.5 AS DOUBLE))", "value"},
		{"abs", "SELECT abs(-9223372036854775808)", "SELECT abs(-9223372036854775808)", "value"},
		{"abs", "SELECT abs('-7')", "SELECT abs(CAST('-7' AS DOUBLE))", "value"},
		{"hex", "SELECT hex(x'00ff')", "SELECT hex(from_hex('00ff'))", "value"},
		{"hex", "SELECT hex(255)", "SELECT hex(CAST(255 AS VARCHAR))", "value"},
		{"round", "SELECT round(1234.5678, -2)", "SELECT round(CAST(1234.5678 AS DOUBLE), 0)", "value"},
		{"char", "SELECT char(72, 105)", "SELECT concat(chr(CAST(72 AS INTEGER)), chr(CAST(105 AS INTEGER)))", "value"},
		{"char", "SELECT char()", "SELECT CAST('' AS VARCHAR)", "value"},
		{"min", "SELECT min(3, 1, 2)", "SELECT least(3, 1, 2)", "value"},
		{
			"count", "SELECT count(column1) FROM (VALUES (1),(NULL)) WHERE 0",
			"SELECT count(column1) FROM (VALUES (1),(NULL)) AS kcook_v(column1) WHERE 0", "value",
		},
		{"count", "SELECT count(*) FROM (VALUES (1, 2)) AS t(a, b)", "SELECT count(*) FROM (VALUES (1, 2)) AS t(a, b)", "value"},
		{"json_patch", `SELECT json(jsonb_patch('{"a":1}', '{"b":2}'))`, `SELECT json(json_merge_patch('{"a":1}', '{"b":2}'))`, "json"},
		{
			"json_group_array", "SELECT json_group_array(column1) OVER (ORDER BY column1) FROM (VALUES (1))",
			"SELECT to_json(list(column1) OVER (ORDER BY column1)) FROM (VALUES (1)) AS kcook_v(column1)", "json",
		},
		{
			"sum", "SELECT total(column1) OVER (ORDER BY column1) FROM (VALUES (1))",
			"SELECT coalesce(sum(CAST(column1 AS DOUBLE)) OVER (ORDER BY column1), 0.0) FROM (VALUES (1)) AS kcook_v(column1)", "value",
		},
		{"strftime", "SELECT strftime('%f', '2024-01-01 00:00:01.250')", "SELECT strftime(TRY_CAST('2024-01-01 00:00:01.250' AS TIMESTAMP), '%S.%g')", "value"},
		{"json_extract", `SELECT json_extract('{"a":1,"b":"x"}', '$.a', '$.b')`, `SELECT to_json(json_extract('{"a":1,"b":"x"}', ['$.a', '$.b']))`, "json"},
		{"json_extract", `SELECT json_extract('{"a":1}', '$.a')`, `SELECT json_extract('{"a":1}', '$.a')`, "sqlite_json_extract"},
		{"json_extract", `SELECT '{"a":"x"}' -> '$.a'`, `SELECT '{"a":"x"}' -> '$.a'`, "json"},
		{"json_extract", `SELECT '{"a":"x"}' ->> 'a'`, `SELECT '{"a":"x"}' ->> 'a'`, "sqlite_json_extract"},
		{"trim", "SELECT ltrim(12300, '0123')", "SELECT ltrim(CAST(12300 AS VARCHAR), CAST('0123' AS VARCHAR))", "value"},
	} {
		p := m.Translate(c.fn, c.sql, DuckDBDialect)
		if p.NotComparable != "" {
			t.Errorf("%s: not comparable: %s", c.sql, p.NotComparable)
			continue
		}
		if p.RefSQL != c.want || p.Mode != c.mode {
			t.Errorf("%s:\n got  %s [%s]\n want %s [%s]", c.sql, p.RefSQL, p.Mode, c.want, c.mode)
		}
	}
}

func TestTranslateNotComparable(t *testing.T) {
	m, _ := loadTestMapping(t)
	for _, c := range []struct{ fn, sql, reason string }{
		{"timediff", "SELECT timediff('2024-03-01', '2024-02-28')", "no timediff"},
		{"unixepoch", "SELECT unixepoch('2024-01-01', '+1 day')", "modifier"},
		{"unixepoch", "SELECT unixepoch('2024-02-30')", "modifier"},
		{"strftime", "SELECT strftime('%s', '2024-01-01')", "%s"},
		{"instr", "SELECT instr(x'01', x'02')", "blob"},
		{"json_group_array", "SELECT json_group_array(column1) FROM (VALUES (1),('a'))", "mixes storage classes"},
		{"group_concat", "SELECT group_concat(a, b) FROM t", "constant separator"},
		{"hex", "SELECT hex(1e20)", "17 significant digits"},
		{"concat", "SELECT concat('a', 0.1234567890123456)", "text forms"},
		{"trim", "SELECT trim('\u00a0x')", "NBSP"},
		{"max", "SELECT max(1, 'a')", "cross-class"},
		{"abs", "SELECT nosuchfn(1)", "no mapping for function nosuchfn"},
		{"abs", "SELECT abs(", "cannot parse"},
	} {
		p := m.Translate(c.fn, c.sql, DuckDBDialect)
		if p.NotComparable == "" || !strings.Contains(p.NotComparable, c.reason) {
			t.Errorf("%s: got %q (ref %q), want reason containing %q", c.sql, p.NotComparable, p.RefSQL, c.reason)
		}
	}
}

func TestMappingValidation(t *testing.T) {
	for name, js := range map[string]string{
		"unknown field":    `{"engine":"x","functions":{"f":{"status":"equivalent","bogus":1}}}`,
		"bad status":       `{"engine":"x","functions":{"f":{"status":"maybe"}}}`,
		"nc without why":   `{"engine":"x","functions":{"f":{"status":"not_comparable"}}}`,
		"broad allow":      `{"engine":"x","functions":{"f":{"status":"equivalent","allow":[{"id":"a","reason":"r","sqlite":["NULL"]}]}}}`,
		"allow no reason":  `{"engine":"x","functions":{"f":{"status":"equivalent","allow":[{"id":"a","sql":"f"}]}}}`,
		"bad kind":         `{"engine":"x","functions":{"f":{"status":"rewrite","rules":[{"args":["strng"]}]}}}`,
		"bad matcher":      `{"engine":"x","functions":{"f":{"status":"rewrite","rules":[{"match":{"0":"@nope"}}]}}}`,
		"group gap":        `{"engine":"x","groups":{"g":["h"]},"functions":{"f":{"status":"equivalent"}}}`,
		"upper-case name":  `{"engine":"x","functions":{"F":{"status":"equivalent"}}}`,
		"equivalent tmpl":  `{"engine":"x","functions":{"f":{"status":"equivalent","rules":[{"template":"g({0})"}]}}}`,
		"bad compare mode": `{"engine":"x","functions":{"f":{"status":"equivalent","compare":"fuzzy"}}}`,
	} {
		if _, err := ParseMapping([]byte(js)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAllowEntriesHaveSources(t *testing.T) {
	m, _ := loadTestMapping(t)
	for name, f := range m.Functions {
		for _, a := range f.Allow {
			if a.Source == "" {
				t.Errorf("%s allow %s: no source", name, a.ID)
			}
		}
		if f.Status == StatusRewrite && f.Reason == "" {
			t.Errorf("%s: rewrite without a reason", name)
		}
	}
}

func TestJudge(t *testing.T) {
	m, _ := loadTestMapping(t)
	plan := func(fn, sql string) Plan {
		p := m.Translate(fn, sql, DuckDBDialect)
		if p.NotComparable != "" {
			t.Fatalf("%s: %s", sql, p.NotComparable)
		}
		return p
	}
	q := func(s ...string) []Value {
		out := make([]Value, len(s))
		for i, x := range s {
			v, err := ParseQuoted(x)
			if err != nil {
				t.Fatal(err)
			}
			out[i] = v
		}
		return out
	}
	sqlErr := &SQLError{Engine: "sqlite", Msg: "integer overflow"}
	refErr := &SQLError{Engine: "duckdb", Class: "Binder", Msg: "no function"}

	if v := Judge(plan("round", "SELECT round(42)"), q("42.0"), nil, q("42"), nil); v.Kind != Agree {
		t.Errorf("round(42): %+v", v)
	}
	if v := Judge(plan("abs", "SELECT abs(-9223372036854775808)"), nil, sqlErr, nil, &SQLError{Engine: "duckdb", Class: "Out of Range", Msg: "Overflow"}); v.Kind != Agree {
		t.Errorf("both errors: %+v", v)
	}
	v := Judge(plan("hex", "SELECT hex(NULL)"), q("''"), nil, []Value{NullValue()}, nil)
	if v.Kind != Disagree || v.Allowed == nil || v.Allowed.ID != "hex-null" {
		t.Errorf("hex(NULL): %+v", v)
	}
	if v := Judge(plan("hex", "SELECT hex(NULL)"), q("'00'"), nil, []Value{NullValue()}, nil); !v.Unexplained() {
		t.Errorf("wrong hex(NULL) excused: %+v", v)
	}
	sumSQL := "SELECT sum(column1) FROM (VALUES (9223372036854775807),(1))"
	if v := Judge(plan("sum", sumSQL), nil, sqlErr, q("9223372036854775808"), nil); v.Allowed == nil {
		t.Errorf("sum overflow not allowlisted: %+v", v)
	}
	if v := Judge(plan("sum", sumSQL), nil, &SQLError{Engine: "sqlite", Msg: "out of memory"}, q("9223372036854775808"), nil); !v.Unexplained() {
		t.Errorf("other sum error excused: %+v", v)
	}
	if v := Judge(plan("abs", "SELECT abs(-5)"), q("5"), nil, nil, refErr); !v.Unexplained() || !strings.Contains(v.Details, "mapping gap") {
		t.Errorf("binder error: %+v", v)
	}
	p := plan("count", "SELECT count(*) OVER (ORDER BY column1) FROM (VALUES (1),(2))")
	if v := Judge(p, q("1", "2"), nil, q("2", "1"), nil); v.Kind != Agree || !slices.Contains(v.Notes, "unordered rows") {
		t.Errorf("unordered rows: %+v", v)
	}
	p.Ordered = true
	if v := Judge(p, q("1", "2"), nil, q("2", "1"), nil); v.Kind != Disagree {
		t.Errorf("ordered rows: %+v", v)
	}
	if v := Judge(p, q("1"), nil, q("1", "2"), nil); v.Kind != Disagree || !strings.Contains(v.Details, "rows") {
		t.Errorf("row count: %+v", v)
	}
}

func TestOutcome(t *testing.T) {
	if got := Outcome([]Value{IntValue(1), NullValue(), TextValue("a")}, nil); got != "1, NULL, 'a'" {
		t.Errorf("got %q", got)
	}
	if got := Outcome(nil, &SQLError{Engine: "duckdb", Class: "Binder", Msg: "x"}); got != "error:Binder Error: x" {
		t.Errorf("got %q", got)
	}
	if got := Outcome(nil, errors.New("boom")); got != "error:boom" {
		t.Errorf("got %q", got)
	}
	for pats, want := range map[string]bool{"NULL": true, "*": true, "error:": false, "1": false} {
		if got := outcomeMatches([]string{pats}, "NULL"); got != want {
			t.Errorf("outcomeMatches(%q, NULL) = %v", pats, got)
		}
	}
}

func TestToolDiscovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KCOOK_DUCKDB_BIN", filepath.Join(dir, "missing"))
	if _, ok := DuckDBBin(dir); ok {
		t.Error("missing binary reported present")
	}
	bin := filepath.Join(dir, "duckdb")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KCOOK_DUCKDB_BIN", bin)
	if p, ok := DuckDBBin(dir); !ok || p != bin {
		t.Errorf("got %s %v", p, ok)
	}
	t.Setenv("KCOOK_DUCKDB_BIN", "")
	if p, _ := DuckDBBin(dir); p != filepath.Join(dir, ".kcook", "tools", "duckdb") {
		t.Errorf("default path %s", p)
	}
	env := withoutEnv([]string{"A=1", "AI_AGENT=x", "AI_AGENTS=y"}, "AI_AGENT")
	if !slices.Equal(env, []string{"A=1", "AI_AGENTS=y"}) {
		t.Errorf("withoutEnv: %v", env)
	}
}
