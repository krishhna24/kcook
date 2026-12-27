package validate

import (
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

type ConsistencyForm string

const (
	FormLiteral     ConsistencyForm = "literal"
	FormColumn      ConsistencyForm = "column"
	FormStrictAny   ConsistencyForm = "strict-any"
	FormStrictTyped ConsistencyForm = "strict-typed"
	FormView        ConsistencyForm = "view"
	FormCTE         ConsistencyForm = "cte"
	FormTrigger     ConsistencyForm = "trigger"
	FormIndexRead   ConsistencyForm = "index-read"
	FormIndexLookup ConsistencyForm = "index-lookup"
	FormFullScan    ConsistencyForm = "full-scan"
	FormAggregate   ConsistencyForm = "aggregate"
	FormWindowAll   ConsistencyForm = "window-partition"
	FormWindowSlide ConsistencyForm = "window-sliding"
	FormSubquery    ConsistencyForm = "subquery-frames"
)

func consistencyTuples(n int) []argTuple {
	var out []argTuple
outer:
	for _, t := range boundaryTuples(n) {
		for _, v := range t {
			if v >= 0 && (BoundaryValues[v].Long || BoundaryValues[v].Subtype || BoundaryValues[v].Class == "error") {
				continue outer
			}
		}
		out = append(out, t)
	}
	return out
}

func strictType(c string) string {
	switch c {
	case "integer":
		return "INTEGER"
	case "real":
		return "REAL"
	case "text":
		return "TEXT"
	case "blob":
		return "BLOB"
	}
	return "ANY"
}

func strictTable(t argTuple) string {
	sig := make([]string, len(t))
	for i := range t {
		sig[i] = strings.ToLower(strictType(t.class(i)))
	}
	return "st_" + strings.Join(sig, "_")
}

func row(key, expr string) string { return fmt.Sprintf("SELECT %s, hex(quote(%s))", key, expr) }

func LiteralScript(name string, tuples []argTuple) string {
	var b strings.Builder
	for k, t := range tuples {
		fmt.Fprintf(&b, "%s;\n", row(strconv.Itoa(k), fmt.Sprintf("%s(%s)", name, strings.Join(t.exprs(), ", "))))
	}
	return b.String()
}

func FormScripts(name string, n int, tuples []argTuple, keys []int, deterministic bool) map[ConsistencyForm]string {
	cols := argColumns(n)
	call := fmt.Sprintf("%s(%s)", name, strings.Join(cols, ", "))
	colDefs := func(typ func(i int) string) string {
		var parts []string
		for i, c := range cols {
			parts = append(parts, c+" "+typ(i))
		}
		return strings.Join(append([]string{"k INTEGER PRIMARY KEY"}, parts...), ", ")
	}
	insert := func(table string, k int, t argTuple) string {
		if n == 0 {
			return fmt.Sprintf("INSERT INTO %s(k) VALUES(%d);\n", table, k)
		}
		return fmt.Sprintf("INSERT INTO %s(k, %s) VALUES(%d, %s);\n", table, strings.Join(cols, ", "), k, strings.Join(t.exprs(), ", "))
	}
	q := func(form ConsistencyForm, key, expr, rest string) string {
		return fmt.Sprintf("SELECT '%s', %s, hex(quote(%s)) %s;\n", form, key, expr, rest)
	}
	var col, anyCol, view, cte, trig, idx strings.Builder
	col.WriteString("CREATE TABLE t(" + colDefs(func(int) string { return "" }) + ");\n")
	anyCol.WriteString("CREATE TABLE s(" + colDefs(func(int) string { return "ANY" }) + ") STRICT;\n")
	view.WriteString(col.String())
	fmt.Fprintf(&view, "CREATE VIEW v AS SELECT k, %s AS r FROM t;\n", call)
	trig.WriteString("CREATE TABLE tin(" + colDefs(func(int) string { return "" }) + ");\n")
	trig.WriteString("CREATE TABLE tout(k INTEGER PRIMARY KEY, r);\n")
	fmt.Fprintf(&trig, "CREATE TRIGGER trg AFTER INSERT ON tin BEGIN INSERT INTO tout VALUES(new.k, %s(%s)); END;\n",
		name, strings.Join(prefixEach("new.", cols), ", "))
	if deterministic {
		idx.WriteString("CREATE TABLE x(" + colDefs(func(int) string { return "" }) + ");\n")
		idx.WriteString("CREATE TABLE t(" + colDefs(func(int) string { return "" }) + ");\n")
	}
	typed := map[string]bool{}
	var strict strings.Builder
	for _, k := range keys {
		t := tuples[k]
		col.WriteString(insert("t", k, t))
		view.WriteString(insert("t", k, t))
		anyCol.WriteString(insert("s", k, t))
		trig.WriteString(insert("tin", k, t))
		tbl := strictTable(t)
		if !typed[tbl] {
			typed[tbl] = true
			strict.WriteString("CREATE TABLE " + tbl + "(" + colDefs(func(i int) string { return strictType(t.class(i)) }) + ") STRICT;\n")
		}
		strict.WriteString(insert(tbl, k, t))
		if deterministic {
			idx.WriteString(insert("t", k, t))
			if k%2 == 0 {
				idx.WriteString(insert("x", k, t))
			}
		}
	}
	if deterministic {
		fmt.Fprintf(&idx, "CREATE INDEX xi ON x(%s, k);\n", call)
		for _, k := range keys {
			if k%2 == 1 {
				idx.WriteString(insert("x", k, tuples[k]))
			}
		}
	}
	for _, k := range keys {
		ks := strconv.Itoa(k)
		col.WriteString(q(FormColumn, "k", call, "FROM t WHERE k="+ks))
		anyCol.WriteString(q(FormStrictAny, "k", call, "FROM s WHERE k="+ks))
		view.WriteString(q(FormView, "k", "r", "FROM v WHERE k="+ks))
		trig.WriteString(q(FormTrigger, "k", "r", "FROM tout WHERE k="+ks))
		t := tuples[k]
		if n == 0 {
			cte.WriteString("WITH c(z) AS MATERIALIZED (SELECT 1) " + q(FormCTE, ks, call, "FROM c"))
		} else {
			fmt.Fprintf(&cte, "WITH c(%s) AS MATERIALIZED (VALUES(%s)) %s", strings.Join(cols, ", "), strings.Join(t.exprs(), ", "),
				q(FormCTE, ks, call, "FROM c"))
		}
		if deterministic {
			idx.WriteString(q(FormIndexRead, "k", call, "FROM x INDEXED BY xi WHERE k="+ks))
			target := fmt.Sprintf("(SELECT %s FROM t WHERE k=%s)", call, ks)
			for _, how := range []struct {
				form ConsistencyForm
				hint string
			}{{FormIndexLookup, "INDEXED BY xi"}, {FormFullScan, "NOT INDEXED"}} {
				fmt.Fprintf(&idx, "SELECT '%s', %s, hex('rows='||count(*)||' sum='||total(k)||' min='||ifnull(min(k),'-')||' max='||ifnull(max(k),'-')) FROM x %s WHERE %s IS %s;\n",
					how.form, ks, how.hint, call, target)
			}
		}
	}
	for _, k := range keys {
		strict.WriteString(q(FormStrictTyped, "k", call, fmt.Sprintf("FROM %s WHERE k=%d", strictTable(tuples[k]), k)))
	}
	out := map[ConsistencyForm]string{
		FormColumn:      col.String(),
		FormStrictAny:   anyCol.String(),
		FormStrictTyped: strict.String(),
		FormView:        view.String(),
		FormCTE:         cte.String(),
		FormTrigger:     trig.String(),
	}
	if deterministic {
		out[FormIndexRead] = idx.String()
	}
	return out
}

func AggregateScripts(name string, n int, tuples []argTuple) (setup, phase1, phase2 string) {
	cols := argColumns(n)
	args := strings.Join(cols, ", ")
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE g(id INTEGER PRIMARY KEY, grp INT, seq INT%s);\n", prefixAll(", ", cols))
	anchor := slices.Repeat([]string{"1"}, n)
	for k, t := range tuples {
		for i, r := range [][]string{t.exprs(), anchor, t.exprs()} {
			if n == 0 {
				fmt.Fprintf(&b, "INSERT INTO g(grp, seq) VALUES(%d, %d);\n", k, i+1)
				continue
			}
			fmt.Fprintf(&b, "INSERT INTO g(grp, seq, %s) VALUES(%d, %d, %s);\n", args, k, i+1, strings.Join(r, ", "))
		}
	}
	setup = b.String()
	var p1, p2 strings.Builder
	for k := range tuples {
		fmt.Fprintf(&p1, "SELECT '%s', %d, hex(quote(%s(%s))) FROM (SELECT * FROM g WHERE grp=%d ORDER BY seq);\n", FormAggregate, k, name, args, k)
		fmt.Fprintf(&p2, "SELECT '%s', %d, hex(quote(r)) FROM (SELECT seq, %s(%s) OVER (ORDER BY seq ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING) AS r FROM g WHERE grp=%d) LIMIT 1;\n",
			FormWindowAll, k, name, args, k)
		fmt.Fprintf(&p2, "SELECT '%s', %d, hex(group_concat(quote(r), '|' ORDER BY seq)) FROM (SELECT seq, %s(%s) OVER (ORDER BY seq ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) AS r FROM g WHERE grp=%d);\n",
			FormWindowSlide, k, name, args, k)
		inner := strings.Join(prefixEach("h.", cols), ", ")
		fmt.Fprintf(&p2, "SELECT '%s', %d, hex(group_concat(quote(r), '|' ORDER BY seq)) FROM (SELECT o.seq AS seq, (SELECT %s(%s) FROM (SELECT * FROM g AS h WHERE h.grp=%d AND h.seq BETWEEN o.seq-1 AND o.seq ORDER BY h.seq) AS h) AS r FROM g AS o WHERE o.grp=%d);\n",
			FormSubquery, k, name, inner, k, k)
	}
	return setup, p1.String(), p2.String()
}

func prefixEach(p string, xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = p + x
	}
	return out
}

func parseRows(out string, withForm bool) map[ConsistencyForm]map[int]string {
	res := map[ConsistencyForm]map[int]string{}
	for line := range strings.SplitSeq(out, "\n") {
		parts := strings.Split(strings.TrimRight(line, "\r"), "|")
		form := FormLiteral
		if withForm {
			if len(parts) != 3 {
				continue
			}
			form, parts = ConsistencyForm(parts[0]), parts[1:]
		}
		if len(parts) != 2 {
			continue
		}
		k, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		v, err := hex.DecodeString(parts[1])
		if err != nil {
			continue
		}
		if res[form] == nil {
			res[form] = map[int]string{}
		}
		res[form][k] = string(v)
	}
	return res
}

type disagreement struct {
	key        int
	formA      ConsistencyForm
	valA       string
	formB      ConsistencyForm
	valB       string
	missingB   bool
	inputLabel string
	inexact    bool
}

var realValueRE = regexp.MustCompile(`\d\.\d|\d[eE][+-]?\d`)

func compareForms(ref map[int]string, got map[ConsistencyForm]map[int]string, expected map[ConsistencyForm]bool, keys []int, label func(int) string) []disagreement {
	refFor := func(f ConsistencyForm) (ConsistencyForm, map[int]string) {
		switch f {
		case FormIndexLookup:
			return FormFullScan, got[FormFullScan]
		case FormSubquery:
			return FormWindowSlide, got[FormWindowSlide]
		case FormWindowSlide, FormFullScan:
			return "", nil
		case FormWindowAll:
			return FormAggregate, ref
		}
		return FormLiteral, ref
	}
	var out []disagreement
	for _, f := range slices.Sorted(maps.Keys(expected)) {
		rf, rm := refFor(f)
		if rm == nil {
			continue
		}
		for _, k := range keys {
			want, ok := rm[k]
			if !ok {
				continue
			}
			v, ok := got[f][k]
			if ok && v == want {
				continue
			}
			out = append(out, disagreement{
				key: k, formA: rf, valA: want, formB: f, valB: v, missingB: !ok, inputLabel: label(k),
				inexact: f == FormSubquery && ok && (realValueRE.MatchString(want) || realValueRE.MatchString(v)),
			})
		}
	}
	return out
}

func (d disagreement) failure(fn string) Failure {
	b := d.valB
	if d.missingB {
		b = "an error"
	}
	return Failure{
		Kind:    KindWrongResult,
		Symbol:  fn,
		Message: fmt.Sprintf("%s%s: %s gives %s, %s gives %s", fn, d.inputLabel, d.formA, d.valA, d.formB, b),
		Raw:     fmt.Sprintf("input %s\n%s: %s\n%s: %s", d.inputLabel, d.formA, d.valA, d.formB, b),
	}
}

func (p *Pipeline) consistency(ctx context.Context, runner *Runner, in Input) StageResult {
	opt := p.Boundary
	if !opt.Consistency {
		return skip(StageConsistency, "disabled (Pipeline.Boundary.Consistency is false)")
	}
	if len(in.Functions) == 0 {
		return skip(StageConsistency, "no functions to check (Input.Functions is empty)")
	}
	san, ok := p.Engine.(engine.Sanitizer)
	if !ok {
		return skip(StageConsistency, "engine cannot run SQL scripts (no engine.Sanitizer)")
	}
	root, err := os.MkdirTemp(runner.TempRoot, "kcook-consistency-")
	if err != nil {
		return StageResult{Failures: []Failure{{Kind: KindInfra, Message: err.Error()}}}
	}
	defer removeTemp(root)
	limits := p.SQLLimits
	if limits == (Limits{}) {
		limits = DefaultSQLLimits
	}
	seq := 0
	run := func(script string) (RunResult, bool) {
		seq++
		dir, err := os.MkdirTemp(root, fmt.Sprintf("c%04d-", seq))
		if err != nil {
			return RunResult{Err: err}, true
		}
		defer removeTemp(dir)
		cmd, ok := san.ScriptCommand(in.WS, dir, script, false)
		if !ok {
			return RunResult{}, false
		}
		cmd.Timeout = opt.timeout()
		return runner.WithLimits(limits).Bind([]string{in.WS.Src, in.WS.Build}, []string{dir}).Run(ctx, cmd), true
	}
	usable := func(res RunResult, what string, st *StageResult) bool {
		switch {
		case res.Err != nil:
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: what + ": " + res.Err.Error()})
			return false
		case res.TimedOut || res.Signal != "":
			f := failuresFromRun(res, []string{in.WS.Src}, KindCrash)[0]
			f.Message = what + ": " + f.Message
			st.Failures = append(st.Failures, f)
			return false
		case res.Truncated:
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: what + ": output truncated, results cannot be compared"})
			return false
		}
		return true
	}

	var st StageResult
	const maxPerFunction = 10
	for _, fs := range in.Functions {
		start := time.Now()
		name := sqlName(fs.SQLName)
		if fs.WindowOnly {
			st.Notes = append(st.Notes, fs.SQLName+": window-only function, no aggregate to compare with")
			continue
		}
		if !fs.Aggregate && !fs.Deterministic {
			st.Notes = append(st.Notes, fs.SQLName+": not deterministic, query paths may legitimately differ")
			continue
		}
		var fails []Failure
		checked, inputs, inexact := 0, 0, 0
		for _, n := range arities(fs, opt.MaxArity) {
			if n == 0 && fs.TimeDependent {
				st.Notes = append(st.Notes, fs.SQLName+"(): reads the current time, skipped")
				continue
			}
			tuples := consistencyTuples(n)
			label := func(k int) string { return "(" + strings.Join(tuples[k].labels(), ", ") + ")" }
			var phase1, phase2 []string
			var expected map[ConsistencyForm]bool
			if fs.Aggregate {
				setup, p1, p2 := AggregateScripts(name, n, tuples)
				phase1, phase2 = []string{setup + p1}, []string{setup + p2}
				expected = map[ConsistencyForm]bool{FormWindowAll: true, FormWindowSlide: true, FormSubquery: true}
			} else {
				phase1 = []string{LiteralScript(name, tuples)}
			}
			res, ok := run(phase1[0])
			if !ok {
				return skip(StageConsistency, "no built engine to run SQL with")
			}
			st.Runs = append(st.Runs, res)
			if !usable(res, fs.SQLName+" literal calls", &st) {
				continue
			}
			ref := parseRows(res.Stdout, fs.Aggregate)
			refRows := ref[FormLiteral]
			if fs.Aggregate {
				refRows = ref[FormAggregate]
			}
			var keys []int
			for k := range tuples {
				if _, ok := refRows[k]; ok {
					keys = append(keys, k)
				}
			}
			inputs += len(keys)
			if len(keys) == 0 {
				continue
			}
			if !fs.Aggregate {
				scripts := FormScripts(name, n, tuples, keys, fs.Deterministic)
				expected = map[ConsistencyForm]bool{}
				for _, f := range slices.Sorted(maps.Keys(scripts)) {
					phase2 = append(phase2, scripts[f])
					expected[f] = true
				}
				if expected[FormIndexRead] {
					expected[FormIndexLookup], expected[FormFullScan] = true, true
				}
			}
			got := map[ConsistencyForm]map[int]string{}
			for _, s := range phase2 {
				res, _ := run(s)
				st.Runs = append(st.Runs, res)
				if !usable(res, fs.SQLName+" query paths", &st) {
					continue
				}
				maps.Copy(got, parseRows(res.Stdout, true))
			}
			for f := range expected {
				if f != FormFullScan && f != FormWindowSlide {
					checked++
				}
			}
			for _, d := range compareForms(refRows, got, expected, keys, label) {
				if d.inexact {
					inexact++
					if inexact <= 3 {
						st.Notes = append(st.Notes, "floating-point inverse, not a failure: "+d.failure(fs.SQLName).Message)
					}
					continue
				}
				if len(fails) < maxPerFunction {
					fails = append(fails, d.failure(fs.SQLName))
				} else if len(fails) == maxPerFunction {
					fails = append(fails, Failure{Kind: KindWrongResult, Symbol: fs.SQLName, Message: fs.SQLName + ": more disagreements not shown"})
				}
			}
		}
		st.Failures = append(st.Failures, fails...)
		st.Notes = append(st.Notes, fmt.Sprintf("%s: %d inputs (literal call succeeded) x %d query paths, %d disagreements, %s",
			fs.SQLName, inputs, checked, len(fails), time.Since(start).Round(time.Millisecond)))
	}
	return st
}
