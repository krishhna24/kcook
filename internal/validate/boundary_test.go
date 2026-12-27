package validate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

func TestBoundaryValueSet(t *testing.T) {
	seen := map[string]bool{}
	classes := map[string]bool{}
	for _, v := range BoundaryValues {
		if seen[v.SQL] {
			t.Errorf("duplicate value %s", v.SQL)
		}
		seen[v.SQL] = true
		classes[v.Class] = true
		switch v.Class {
		case "null", "integer", "real", "text", "blob", "error":
		default:
			t.Errorf("%s: unknown class %q", v.Label, v.Class)
		}
	}
	for _, c := range []string{"null", "integer", "real", "text", "blob"} {
		if !classes[c] {
			t.Errorf("no value of storage class %s", c)
		}
	}
	for _, must := range []string{
		"NULL", "''", "x''", "zeroblob(0)", "'a'||char(0)||'b'", "0", "-0.0", "1", "-1",
		"9223372036854775807", "-9223372036854775808", "1e308", "-1e308", "4.9e-324", "9e999", "'+Inf'", "'12'",
	} {
		if !seen[must] {
			t.Errorf("value set lacks %s", must)
		}
	}
}

func TestBoundaryTuples(t *testing.T) {
	if got := boundaryTuples(0); len(got) != 1 || len(got[0]) != 0 {
		t.Errorf("arity 0: %v", got)
	}
	nv := len(BoundaryValues)
	if got := len(boundaryTuples(1)); got != nv {
		t.Errorf("arity 1: %d tuples, want %d", got, nv)
	}
	t2 := boundaryTuples(2)
	core := 0
	for _, v := range BoundaryValues {
		if v.Core {
			core++
		}
	}
	if len(t2) > 2*3*nv+core*core || len(t2) < 2*3*nv {
		t.Errorf("arity 2: %d tuples", len(t2))
	}
	for pos := range 3 {
		hit := map[int]bool{}
		for _, tu := range boundaryTuples(3) {
			hit[tu[pos]] = true
		}
		for v := range BoundaryValues {
			if !hit[v] {
				t.Errorf("arity 3: value %d never in position %d", v, pos)
			}
		}
	}
	keys := map[string]bool{}
	for _, tu := range t2 {
		k := fmt.Sprint([]int(tu))
		if keys[k] {
			t.Errorf("duplicate tuple %v", tu)
		}
		keys[k] = true
	}
}

func TestBoundaryCallsScalar(t *testing.T) {
	calls := BoundaryCalls(engine.FunctionShape{SQLName: "kcook_charat", NArg: 2}, 0)
	if len(calls) != len(boundaryTuples(2)) {
		t.Errorf("%d calls for %d tuples", len(calls), len(boundaryTuples(2)))
	}
	want := map[string]bool{
		"SELECT kcook_charat(NULL, 1);":                                   false,
		"SELECT kcook_charat('a'||char(0)||'b', NULL);":                   false,
		"SELECT kcook_charat('abc', -9223372036854775808);":               false,
		"SELECT kcook_charat(CAST(x'ff' AS TEXT), 'abc');":                false,
		"SELECT kcook_charat(9223372036854775807, -9223372036854775808);": false,
	}
	long := 0
	for _, c := range calls {
		if _, ok := want[c.SQL]; ok {
			want[c.SQL] = true
		}
		if strings.Contains(c.SQL, "zeroblob(500000)") {
			long++
			if !strings.HasPrefix(c.SQL, "WITH c(r) AS MATERIALIZED") {
				t.Errorf("long input printed in full: %s", c.SQL)
			}
		}
		if len(c.Setup) != 0 {
			t.Errorf("scalar call has setup: %v", c)
		}
	}
	for sql, ok := range want {
		if !ok {
			t.Errorf("missing call %s", sql)
		}
	}
	if long == 0 {
		t.Error("no long-string calls")
	}
	v := BoundaryCalls(engine.FunctionShape{SQLName: "printf", NArg: -1}, 0)
	if v[0].SQL != "SELECT printf();" {
		t.Errorf("variadic starts with %q", v[0].SQL)
	}
	if len(v) != 1+len(boundaryTuples(1))+len(boundaryTuples(2))+len(boundaryTuples(3)) {
		t.Errorf("variadic: %d calls", len(v))
	}
	if c := BoundaryCalls(engine.FunctionShape{SQLName: "weird name", NArg: 0}, 0); c[0].SQL != `SELECT "weird name"();` {
		t.Errorf("quoted name: %s", c[0].SQL)
	}
}

func TestBoundaryCallsAggregate(t *testing.T) {
	calls := BoundaryCalls(engine.FunctionShape{SQLName: "sum", NArg: 1, Aggregate: true, Window: true, Inverse: true}, 0)
	var agg, win, empty int
	for _, c := range calls {
		switch {
		case strings.HasSuffix(c.Label, " aggregate"):
			agg++
		case strings.HasSuffix(c.Label, " window"):
			win++
			if !strings.Contains(c.SQL, "ROWS BETWEEN 1 PRECEDING AND CURRENT ROW") {
				t.Errorf("window call without a sliding frame: %s", c.SQL)
			}
		case strings.Contains(c.Label, "empty table"):
			empty++
		}
		if len(c.Setup) == 0 || !strings.HasPrefix(c.Setup[0], "CREATE TABLE IF NOT EXISTS g1(") {
			t.Errorf("aggregate call without table setup: %+v", c)
		}
	}
	if agg != len(boundaryTuples(1)) || win != agg || empty != 1 {
		t.Errorf("aggregate %d, window %d, empty %d", agg, win, empty)
	}
	c := calls[0]
	if len(c.Setup) != 4 || !strings.Contains(c.Setup[1], "VALUES(1, 1, NULL)") || !strings.Contains(c.Setup[2], "VALUES(1, 2, 1)") ||
		!strings.Contains(c.Setup[3], "VALUES(1, 3, NULL)") {
		t.Errorf("group rows: %q", c.Setup)
	}
	for _, c := range BoundaryCalls(engine.FunctionShape{SQLName: "ntile", NArg: 1, Window: true, WindowOnly: true}, 0) {
		if !strings.Contains(c.SQL, " OVER (") && !strings.Contains(c.Label, "empty") {
			t.Errorf("window-only function called as aggregate: %s", c.SQL)
		}
	}
}

func TestRenderScriptDedupesSetup(t *testing.T) {
	calls := []SweepCall{
		{Setup: []string{"CREATE TABLE a(x);", "INSERT INTO a VALUES(1);"}, SQL: "SELECT 1;"},
		{Setup: []string{"CREATE TABLE a(x);", "INSERT INTO a VALUES(2);"}, SQL: "SELECT 2;"},
	}
	want := "CREATE TABLE a(x);\nINSERT INTO a VALUES(1);\nSELECT 1;\nINSERT INTO a VALUES(2);\nSELECT 2;\n"
	if got := renderScript(calls); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestMarkers(t *testing.T) {
	s := renderMarked([]SweepCall{{SQL: "SELECT 1;"}, {Setup: []string{"CREATE TABLE a(x);"}, SQL: "SELECT 2;"}}, 7)
	if s != "/*kcook:7*/ SELECT 1;\nCREATE TABLE a(x);\n/*kcook:8*/ SELECT 2;\n" {
		t.Errorf("marked script:\n%s", s)
	}
	stderr := "/*kcook:7*/ SELECT 1;\nCREATE TABLE a(x);\n/*kcook:8*/ SELECT 2;\n" + readFixture(t, "ubsan_null_kcook.txt")
	if n := lastMarker(stderr); n != 8 {
		t.Errorf("lastMarker = %d, want 8", n)
	}
	if n := lastMarker("no trace"); n != -1 {
		t.Errorf("lastMarker without trace = %d", n)
	}
}
