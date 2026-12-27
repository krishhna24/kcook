package validate

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestConsistencyTuplesExcludeLongAndErrors(t *testing.T) {
	for _, tu := range consistencyTuples(2) {
		for _, v := range tu {
			if v >= 0 && (BoundaryValues[v].Long || BoundaryValues[v].Class == "error") {
				t.Fatalf("tuple %v has %s", tu, BoundaryValues[v].Label)
			}
		}
	}
}

func TestFormScripts(t *testing.T) {
	tuples := consistencyTuples(2)
	keys := []int{0, 1, 2, 3}
	s := FormScripts("f", 2, tuples, keys, true)
	for _, f := range []ConsistencyForm{FormColumn, FormStrictAny, FormStrictTyped, FormView, FormCTE, FormTrigger, FormIndexRead} {
		if s[f] == "" {
			t.Errorf("no script for %s", f)
		}
	}
	checks := map[ConsistencyForm][]string{
		FormColumn:      {"CREATE TABLE t(k INTEGER PRIMARY KEY, a0 , a1 );", "SELECT 'column', k, hex(quote(f(a0, a1))) FROM t WHERE k=3;"},
		FormStrictAny:   {") STRICT;", "a0 ANY"},
		FormStrictTyped: {"CREATE TABLE st_text_any(", "a0 TEXT, a1 ANY) STRICT;", "FROM st_blob_any WHERE k=3;"},
		FormView:        {"CREATE VIEW v AS SELECT k, f(a0, a1) AS r FROM t;"},
		FormCTE:         {"AS MATERIALIZED (VALUES("},
		FormTrigger:     {"INSERT INTO tout VALUES(new.k, f(new.a0, new.a1));"},
		FormIndexRead:   {"CREATE INDEX xi ON x(f(a0, a1), k);", "FROM x INDEXED BY xi WHERE k=", "NOT INDEXED"},
	}
	for f, subs := range checks {
		for _, sub := range subs {
			if !strings.Contains(s[f], sub) {
				t.Errorf("%s script lacks %q:\n%s", f, sub, s[f])
			}
		}
	}
	idx := s[FormIndexRead]
	ci := strings.Index(idx, "CREATE INDEX")
	if !strings.Contains(idx[:ci], "INSERT INTO x(k, a0, a1) VALUES(0,") || !strings.Contains(idx[ci:], "INSERT INTO x(k, a0, a1) VALUES(1,") {
		t.Error("index rows are not split around CREATE INDEX")
	}
	if _, ok := FormScripts("f", 2, tuples, keys, false)[FormIndexRead]; ok {
		t.Error("index form for a non-deterministic function")
	}
}

func hexq(s string) string { return strings.ToUpper(hex.EncodeToString([]byte(s))) }

func TestParseRowsAndCompare(t *testing.T) {
	lit := parseRows("0|"+hexq("'a'")+"\n1|"+hexq("NULL")+"\n2|"+hexq("X'00'")+"\ngarbage\n", false)[FormLiteral]
	if lit[0] != "'a'" || lit[1] != "NULL" || lit[2] != "X'00'" || len(lit) != 3 {
		t.Fatalf("literal rows: %v", lit)
	}
	out := strings.Join([]string{
		"column|0|" + hexq("'a'"), "column|1|" + hexq("NULL"), "column|2|" + hexq("X'00'"),
		"view|0|" + hexq("'b'"), "view|2|" + hexq("X'00'"),
		"index-lookup|0|" + hexq("rows=1"), "full-scan|0|" + hexq("rows=2"),
	}, "\n")
	got := parseRows(out, true)
	exp := map[ConsistencyForm]bool{FormColumn: true, FormView: true, FormIndexLookup: true, FormFullScan: true}
	ds := compareForms(lit, got, exp, []int{0, 1, 2}, func(k int) string { return "(k)" })
	var msgs []string
	for _, d := range ds {
		msgs = append(msgs, d.failure("f").Message)
	}
	want := []string{
		"f(k): full-scan gives rows=2, index-lookup gives rows=1",
		"f(k): literal gives 'a', view gives 'b'",
		"f(k): literal gives NULL, view gives an error",
	}
	if strings.Join(msgs, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(msgs, "\n"), strings.Join(want, "\n"))
	}
	for _, d := range ds {
		if f := d.failure("f"); f.Kind != KindWrongResult {
			t.Errorf("kind %s", f.Kind)
		}
	}
}

func TestAggregateScripts(t *testing.T) {
	setup, p1, p2 := AggregateScripts("sum", 1, consistencyTuples(1)[:2])
	for _, sub := range []string{"CREATE TABLE g(id INTEGER PRIMARY KEY, grp INT, seq INT, a0);", "VALUES(0, 1, NULL)", "VALUES(0, 2, 1)", "VALUES(1, 3, ''"} {
		if !strings.Contains(setup, sub) {
			t.Errorf("setup lacks %q:\n%s", sub, setup)
		}
	}
	if !strings.Contains(p1, "SELECT 'aggregate', 1, hex(quote(sum(a0))) FROM (SELECT * FROM g WHERE grp=1 ORDER BY seq);") {
		t.Errorf("phase 1:\n%s", p1)
	}
	for _, sub := range []string{
		"'window-partition'", "ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING",
		"'window-sliding'", "ROWS BETWEEN 1 PRECEDING AND CURRENT ROW", "'subquery-frames'", "h.seq BETWEEN o.seq-1 AND o.seq",
	} {
		if !strings.Contains(p2, sub) {
			t.Errorf("phase 2 lacks %q", sub)
		}
	}
}

func TestSlidingInverseOnRealsIsNotAFailure(t *testing.T) {
	got := map[ConsistencyForm]map[int]string{
		FormWindowSlide: {0: "9.0e+999|9.0e+999|NULL", 1: "1|2|3"},
		FormSubquery:    {0: "9.0e+999|9.0e+999|9.0e+999", 1: "1|2|4"},
	}
	ds := compareForms(nil, got, map[ConsistencyForm]bool{FormWindowSlide: true, FormSubquery: true}, []int{0, 1}, func(int) string { return "" })
	if len(ds) != 2 || !ds[0].inexact || ds[1].inexact {
		t.Errorf("got %+v, want key 0 inexact (reals), key 1 a failure (integers)", ds)
	}
}

func TestConsistencyTuplesExcludeSubtypes(t *testing.T) {
	for _, n := range []int{1, 2} {
		for _, tp := range consistencyTuples(n) {
			for _, v := range tp {
				if v >= 0 && BoundaryValues[v].Subtype {
					t.Fatalf("arity %d: tuple uses subtype value %s", n, BoundaryValues[v].Label)
				}
			}
		}
	}
}
