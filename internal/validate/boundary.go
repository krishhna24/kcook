package validate

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

type BoundaryValue struct {
	Label   string
	SQL     string
	Class   string
	Long    bool
	Subtype bool
	Core    bool
}

var BoundaryValues = []BoundaryValue{
	{Label: "NULL", SQL: "NULL", Class: "null", Core: true},
	{Label: "empty text", SQL: "''", Class: "text", Core: true},
	{Label: "empty blob", SQL: "x''", Class: "blob", Core: true},
	{Label: "zeroblob(0)", SQL: "zeroblob(0)", Class: "blob"},
	{Label: "blob NUL", SQL: "x'00'", Class: "blob"},
	{Label: "blob with NUL", SQL: "x'010203000405'", Class: "blob"},
	{Label: "char(0)", SQL: "char(0)", Class: "text"},
	{Label: "text with NUL", SQL: "'a'||char(0)||'b'", Class: "text", Core: true},
	{Label: "utf8 0xff", SQL: "CAST(x'ff' AS TEXT)", Class: "text", Core: true},
	{Label: "utf8 truncated lead", SQL: "CAST(x'61c3' AS TEXT)", Class: "text"},
	{Label: "utf8 lone continuation", SQL: "CAST(x'80' AS TEXT)", Class: "text"},
	{Label: "utf8 surrogate", SQL: "CAST(x'eda080' AS TEXT)", Class: "text"},
	{Label: "utf8 > U+10FFFF", SQL: "CAST(x'f4908080' AS TEXT)", Class: "text"},
	{Label: "multibyte", SQL: "'h€llo wörld'", Class: "text", Core: true},
	{Label: "U+10FFFF", SQL: "char(1114111)", Class: "text"},
	{Label: "BOM", SQL: "char(65279)", Class: "text"},
	{Label: "plain text", SQL: "'abc'", Class: "text"},
	{Label: "1e6-char text", SQL: "replace(hex(zeroblob(500000)),'0','a')", Class: "text", Long: true},
	{Label: "1e6-byte blob", SQL: "zeroblob(1000000)", Class: "blob", Long: true},
	{Label: "0", SQL: "0", Class: "integer", Core: true},
	{Label: "1", SQL: "1", Class: "integer", Core: true},
	{Label: "-1", SQL: "-1", Class: "integer", Core: true},
	{Label: "2", SQL: "2", Class: "integer"},
	{Label: "INT32_MAX", SQL: "2147483647", Class: "integer"},
	{Label: "INT32_MAX+1", SQL: "2147483648", Class: "integer"},
	{Label: "INT32_MIN", SQL: "-2147483648", Class: "integer"},
	{Label: "INT32_MIN-1", SQL: "-2147483649", Class: "integer"},
	{Label: "INT64_MAX", SQL: "9223372036854775807", Class: "integer", Core: true},
	{Label: "INT64_MIN", SQL: "-9223372036854775808", Class: "integer", Core: true},
	{Label: "INT64_MIN+1", SQL: "-9223372036854775807", Class: "integer"},
	{Label: "0.0", SQL: "0.0", Class: "real"},
	{Label: "-0.0", SQL: "-0.0", Class: "real", Core: true},
	{Label: "0.5", SQL: "0.5", Class: "real"},
	{Label: "-0.99999", SQL: "-0.99999", Class: "real"},
	{Label: "1e308", SQL: "1e308", Class: "real"},
	{Label: "-1e308", SQL: "-1e308", Class: "real"},
	{Label: "DBL_MAX", SQL: "1.7976931348623157e308", Class: "real"},
	{Label: "DBL_MIN", SQL: "2.2250738585072014e-308", Class: "real"},
	{Label: "denormal min", SQL: "4.9e-324", Class: "real"},
	{Label: "+Inf", SQL: "9e999", Class: "real", Core: true},
	{Label: "-Inf", SQL: "-9e999", Class: "real"},
	{Label: "1e21 (beyond int64)", SQL: "999999999999999999999", Class: "real"},
	{Label: "2^63 as real", SQL: "9223372036854775808.0", Class: "real"},
	{Label: "Inf-Inf (NaN→NULL)", SQL: "(9e999-9e999)", Class: "null"},
	{Label: "0*Inf (NaN→NULL)", SQL: "(0.0*9e999)", Class: "null"},
	{Label: "'12'", SQL: "'12'", Class: "text"},
	{Label: "' 12 '", SQL: "' 12 '", Class: "text"},
	{Label: "'-0'", SQL: "'-0'", Class: "text"},
	{Label: "'1e3'", SQL: "'1e3'", Class: "text"},
	{Label: "'0x10'", SQL: "'0x10'", Class: "text"},
	{Label: "'12abc'", SQL: "'12abc'", Class: "text"},
	{Label: "'+Inf'", SQL: "'+Inf'", Class: "text"},
	{Label: "'-Infinity'", SQL: "'-Infinity'", Class: "text"},
	{Label: "'NaN'", SQL: "'NaN'", Class: "text"},
	{Label: "'9223372036854775808'", SQL: "'9223372036854775808'", Class: "text"},
	{Label: "'-9223372036854775809'", SQL: "'-9223372036854775809'", Class: "text"},
	{Label: "'%'", SQL: "'%'", Class: "text"},
	{Label: "'%s%n%999999999d'", SQL: "'%s%n%999999999d'", Class: "text"},
	{Label: "truncated JSON", SQL: "'{\"a\":'", Class: "text"},
	{Label: "date edge", SQL: "'9999-12-31 23:59:59.999'", Class: "text"},
	{Label: "CAST('12' AS INTEGER)", SQL: "CAST('12' AS INTEGER)", Class: "integer"},
	{Label: "CAST(1.5 AS TEXT)", SQL: "CAST(1.5 AS TEXT)", Class: "text"},
	{Label: "CAST('abc' AS BLOB)", SQL: "CAST('abc' AS BLOB)", Class: "blob"},
	{Label: "CAST(-1 AS BLOB)", SQL: "CAST(-1 AS BLOB)", Class: "blob"},
	{Label: "UNION ALL subquery", SQL: "(SELECT 'abc' UNION ALL SELECT x'')", Class: "text"},
	{Label: "printf('%s',NULL)", SQL: "printf('%s',NULL)", Class: "text"},
	{Label: "unhex('zz')", SQL: "unhex('zz')", Class: "null"},
	{Label: "json('[]')", SQL: "json('[]')", Class: "text", Subtype: true},
	{Label: "abs(INT64_MIN)", SQL: "abs(-9223372036854775808)", Class: "error"},
	{Label: "zeroblob(2^31-1)", SQL: "zeroblob(2147483647)", Class: "error"},

	{Label: "cp 0x7F", SQL: "127", Class: "integer"},
	{Label: "cp 0x80", SQL: "128", Class: "integer"},
	{Label: "cp 0x7FF", SQL: "2047", Class: "integer"},
	{Label: "cp 0x800", SQL: "2048", Class: "integer"},
	{Label: "cp U+20AC", SQL: "8364", Class: "integer"},
	{Label: "cp 0xD800 (surrogate)", SQL: "55296", Class: "integer"},
	{Label: "cp 0xDFFF (surrogate)", SQL: "57343", Class: "integer"},
	{Label: "cp 0xFFFF", SQL: "65535", Class: "integer"},
	{Label: "cp 0x10000", SQL: "65536", Class: "integer"},
	{Label: "cp 0x40000 (bit 18)", SQL: "262144", Class: "integer"},
	{Label: "cp 0x10FFFF", SQL: "1114111", Class: "integer"},
	{Label: "cp 0x110000 (out of range)", SQL: "1114112", Class: "integer"},
	{Label: "U+0080", SQL: "char(128)", Class: "text"},
	{Label: "U+07FF", SQL: "char(2047)", Class: "text"},
	{Label: "U+0800", SQL: "char(2048)", Class: "text"},
	{Label: "U+FFFF", SQL: "char(65535)", Class: "text"},
	{Label: "U+10000", SQL: "char(65536)", Class: "text"},
	{Label: "surrogate U+D800", SQL: "char(55296)", Class: "text"},
	{Label: "3-byte char", SQL: "'€'", Class: "text"},
	{Label: "4-byte char", SQL: "'😀'", Class: "text"},
	{Label: "utf8 stray continuations", SQL: "CAST(x'808041' AS TEXT)", Class: "text"},
	{Label: "utf8 overlong", SQL: "CAST(x'c0af' AS TEXT)", Class: "text"},
	{Label: "blob 0x80 0xBF", SQL: "x'80bf'", Class: "blob"},
	{Label: "blob NUL + high bytes", SQL: "x'00808001'", Class: "blob"},
	{Label: "1.5e-31", SQL: "1.5e-31", Class: "real"},
	{Label: "2.345", SQL: "2.345", Class: "real"},
	{Label: "0.1", SQL: "0.1", Class: "real"},
	{Label: "month end", SQL: "'2024-01-31'", Class: "text"},
	{Label: "leap day", SQL: "'2024-02-29'", Class: "text"},
	{Label: "year end with time", SQL: "'2023-12-31 10:00'", Class: "text"},
	{Label: "year 1", SQL: "'0001-01-01'", Class: "text"},
	{Label: "JSON nested array", SQL: "'[10,20,30,[40,50]]'", Class: "text"},
	{Label: "JSON object", SQL: `'{"a":1}'`, Class: "text"},
	{Label: "path $[#-1]", SQL: "'$[#-1]'", Class: "text"},
	{Label: "path label [0]", SQL: "'[0]'", Class: "text"},
	{Label: "path $.a", SQL: "'$.a'", Class: "text"},
}

var boundaryAnchors = []string{"NULL", "1", "'abc'"}

type BoundaryOptions struct {
	Enabled     bool
	Consistency bool
	ChunkSize   int
	Timeout     time.Duration
	CallTimeout time.Duration
	MaxFailures int
	MaxArity    int
}

func (o BoundaryOptions) chunk() int       { return orInt(o.ChunkSize, 40) }
func (o BoundaryOptions) maxFailures() int { return orInt(o.MaxFailures, 5) }
func (o BoundaryOptions) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return 2 * time.Minute
}

func (o BoundaryOptions) callTimeout() time.Duration {
	if o.CallTimeout > 0 {
		return o.CallTimeout
	}
	return 30 * time.Second
}

func orInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

type SweepCall struct {
	Label string
	Setup []string
	SQL   string
}

var sqlIdentRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func sqlName(n string) string {
	if sqlIdentRE.MatchString(n) {
		return n
	}
	return `"` + strings.ReplaceAll(n, `"`, `""`) + `"`
}

func arities(fs engine.FunctionShape, maxArity int) []int {
	if fs.NArg >= 0 {
		return []int{fs.NArg}
	}
	var out []int
	for n := 0; n <= orInt(maxArity, 3); n++ {
		out = append(out, n)
	}
	return out
}

type argTuple []int

func (t argTuple) exprs() []string {
	out := make([]string, len(t))
	for i, v := range t {
		if v < 0 {
			out[i] = boundaryAnchors[-1-v]
		} else {
			out[i] = BoundaryValues[v].SQL
		}
	}
	return out
}

func (t argTuple) labels() []string {
	out := make([]string, len(t))
	for i, v := range t {
		if v < 0 {
			out[i] = boundaryAnchors[-1-v]
		} else {
			out[i] = BoundaryValues[v].Label
		}
	}
	return out
}

func (t argTuple) long() bool {
	for _, v := range t {
		if v >= 0 && BoundaryValues[v].Long {
			return true
		}
	}
	return false
}

func (t argTuple) class(i int) string {
	if t[i] < 0 {
		switch boundaryAnchors[-1-t[i]] {
		case "NULL":
			return "null"
		case "1":
			return "integer"
		}
		return "text"
	}
	return BoundaryValues[t[i]].Class
}

func boundaryTuples(n int) []argTuple {
	if n == 0 {
		return []argTuple{{}}
	}
	seen := map[string]bool{}
	var out []argTuple
	add := func(t argTuple) {
		k := fmt.Sprint([]int(t))
		if !seen[k] {
			seen[k] = true
			out = append(out, append(argTuple(nil), t...))
		}
	}
	for pos := range n {
		for a := range boundaryAnchors {
			for v := range BoundaryValues {
				t := make(argTuple, n)
				for i := range t {
					t[i] = -1 - a
				}
				t[pos] = v
				add(t)
			}
		}
	}
	if n <= 2 {
		var core []int
		for i, v := range BoundaryValues {
			if v.Core {
				core = append(core, i)
			}
		}
		var rec func(t argTuple)
		rec = func(t argTuple) {
			if len(t) == n {
				add(t)
				return
			}
			for _, c := range core {
				rec(append(t, c))
			}
		}
		rec(nil)
	}
	return out
}

func BoundaryCalls(fs engine.FunctionShape, maxArity int) []SweepCall {
	name := sqlName(fs.SQLName)
	var calls []SweepCall
	for _, n := range arities(fs, maxArity) {
		tuples := boundaryTuples(n)
		if !fs.Aggregate && !fs.WindowOnly {
			for _, t := range tuples {
				call := fmt.Sprintf("%s(%s)", name, strings.Join(t.exprs(), ", "))
				sql := "SELECT " + call + ";"
				if t.long() {
					sql = fmt.Sprintf("WITH c(r) AS MATERIALIZED (SELECT %s) SELECT typeof(r), length(r), length(hex(r)), quote(substr(r,1,32)) FROM c;", call)
				}
				calls = append(calls, SweepCall{Label: fmt.Sprintf("%s(%s)", fs.SQLName, strings.Join(t.labels(), ", ")), SQL: sql})
			}
			continue
		}
		cols := argColumns(n)
		table := fmt.Sprintf("g%d", n)
		create := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s(id INTEGER PRIMARY KEY, grp INT, seq INT%s);", table, prefixAll(", ", cols))
		args := strings.Join(cols, ", ")
		anchor := slices.Repeat([]string{"1"}, n)
		if n == 0 {
			calls = append(calls, aggCalls(fs, name, table, create, args, 0, nil, anchor, "()")...)
			continue
		}
		for k, t := range tuples {
			calls = append(calls, aggCalls(fs, name, table, create, args, k+1, t.exprs(), anchor,
				fmt.Sprintf("(%s)", strings.Join(t.labels(), ", ")))...)
		}
		calls = append(calls, SweepCall{
			Label: fs.SQLName + " over an empty table", Setup: []string{create},
			SQL: fmt.Sprintf("SELECT %s(%s) FROM %s WHERE 0;", name, args, table),
		})
	}
	return calls
}

func argColumns(n int) []string {
	cols := make([]string, n)
	for i := range cols {
		cols[i] = fmt.Sprintf("a%d", i)
	}
	return cols
}

func prefixAll(p string, xs []string) string {
	var b strings.Builder
	for _, x := range xs {
		b.WriteString(p + x)
	}
	return b.String()
}

func aggCalls(fs engine.FunctionShape, name, table, create, args string, grp int, vals, anchor []string, label string) []SweepCall {
	setup := []string{create}
	rows := [][]string{vals, anchor, vals}
	for i, r := range rows {
		ins := fmt.Sprintf("INSERT INTO %s(grp, seq) VALUES(%d, %d);", table, grp, i+1)
		if len(r) > 0 {
			ins = fmt.Sprintf("INSERT INTO %s(grp, seq, %s) VALUES(%d, %d, %s);", table, args, grp, i+1, strings.Join(r, ", "))
		}
		setup = append(setup, ins)
	}
	where := fmt.Sprintf("WHERE grp=%d", grp)
	var out []SweepCall
	if fs.Aggregate {
		out = append(out, SweepCall{
			Label: fs.SQLName + label + " aggregate", Setup: setup,
			SQL: fmt.Sprintf("SELECT %s(%s) FROM %s %s;", name, args, table, where),
		})
	}
	if fs.Window || fs.WindowOnly {
		out = append(out, SweepCall{
			Label: fs.SQLName + label + " window", Setup: setup,
			SQL: fmt.Sprintf("SELECT %s(%s) OVER (ORDER BY seq ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) FROM %s %s;", name, args, table, where),
		})
	}
	return out
}

func renderScript(calls []SweepCall) string {
	var b strings.Builder
	done := map[string]bool{}
	for _, c := range calls {
		for _, s := range c.Setup {
			if !done[s] {
				done[s] = true
				b.WriteString(s + "\n")
			}
		}
		b.WriteString(c.SQL + "\n")
	}
	return b.String()
}

func renderMarked(calls []SweepCall, first int) string {
	marked := make([]SweepCall, len(calls))
	for i, c := range calls {
		c.SQL = fmt.Sprintf("/*kcook:%d*/ %s", first+i, c.SQL)
		marked[i] = c
	}
	return renderScript(marked)
}

var markerRE = regexp.MustCompile(`/\*kcook:(\d+)\*/`)

func lastMarker(stderr string) int {
	m := markerRE.FindAllStringSubmatch(stderr, -1)
	if len(m) == 0 {
		return -1
	}
	n, err := strconv.Atoi(m[len(m)-1][1])
	if err != nil {
		return -1
	}
	return n
}

func defectKey(f Failure, label string) string {
	k := fmt.Sprintf("%s|%s:%d", f.Kind, f.File, f.Line)
	if f.File == "" {
		k += "|" + strings.TrimPrefix(f.Message, label)
	}
	return k
}

func (p *Pipeline) boundary(ctx context.Context, runner, build *Runner, in Input) StageResult {
	opt := p.Boundary
	if !opt.Enabled {
		return skip(StageBoundary, "disabled (Pipeline.Boundary.Enabled is false)")
	}
	if len(in.Functions) == 0 {
		return skip(StageBoundary, "no functions to sweep (Input.Functions is empty)")
	}
	san, ok := p.Engine.(engine.Sanitizer)
	if !ok {
		return skip(StageBoundary, "engine has no sanitizer build")
	}
	if ok, why := probeSanitizer(ctx, build, san); !ok {
		return skip(StageBoundary, why)
	}
	var st StageResult
	if !buildSanitized(ctx, build, san, in, &st) {
		return st
	}
	root, err := os.MkdirTemp(runner.TempRoot, "kcook-boundary-")
	if err != nil {
		st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: err.Error()})
		return st
	}
	defer removeTemp(root)
	loc := func(file string, line int) (string, int, bool) { return san.SourceLocation(in.WS, file, line) }
	ro := in.readOnly()
	seq := 0
	run := func(script string, timeout time.Duration) (RunResult, bool) {
		seq++
		dir, err := os.MkdirTemp(root, fmt.Sprintf("s%04d-", seq))
		if err != nil {
			return RunResult{Err: err}, true
		}
		defer removeTemp(dir)
		cmd, ok := san.ScriptCommand(in.WS, dir, script, true)
		if !ok {
			return RunResult{}, false
		}
		cmd.Timeout = timeout
		return runner.WithLimits(SanitizerLimits).Bind(ro, []string{dir}).Run(ctx, cmd), true
	}

	for _, fs := range in.Functions {
		start := time.Now()
		calls := BoundaryCalls(fs, opt.MaxArity)
		var fails []Failure
		var inconclusive []string
		seen := map[string]bool{}
		scripts, dups := 0, 0
		judge := func(cs []SweepCall, first int, label string, timeout time.Duration) (RunResult, Failure, bool, bool) {
			res, ok := run(renderMarked(cs, first), timeout)
			scripts++
			if !ok {
				return res, Failure{}, false, false
			}
			f, failed, inc := judgeSanitized(label, res, loc)
			if inc != "" {
				inconclusive = append(inconclusive, inc)
			}
			return res, f, failed, true
		}
		todo := calls
	sweep:
		for len(todo) > 0 && len(fails) < opt.maxFailures() && scripts < 4*len(calls)/opt.chunk()+64 {
			chunk := todo[:min(opt.chunk(), len(todo))]
			first := len(calls) - len(todo)
			res, f, failed, ok := judge(chunk, first, fmt.Sprintf("%s (calls %d-%d)", fs.SQLName, first+1, first+len(chunk)), opt.timeout())
			if !ok {
				return skip(StageBoundary, "sanitized engine was not built")
			}
			if !failed {
				todo = todo[len(chunk):]
				continue
			}
			if f.Kind == KindInfra {
				st.Runs = append(st.Runs, res)
				fails = append(fails, f)
				break sweep
			}
			hi := lastMarker(res.Stderr) - first + 1
			if hi < 1 || hi > len(chunk) {
				lo := 1
				hi = len(chunk)
				for lo < hi {
					mid := (lo + hi) / 2
					_, _, failedMid, _ := judge(chunk[:mid], first, "prefix", opt.callTimeout())
					if failedMid {
						hi = mid
					} else {
						lo = mid + 1
					}
				}
			}
			c := chunk[hi-1]
			todo = todo[hi:]
			f, _, _ = judgeSanitized(c.Label, res, loc)
			if key := defectKey(f, c.Label); seen[key] {
				dups++
				continue
			}
			r1, f1, alone, _ := judge([]SweepCall{c}, first+hi-1, c.Label, opt.callTimeout())
			if alone {
				f1.Raw = "SQL: " + c.SQL + "\n" + f1.Raw
			} else {
				f1, r1 = f, res
				f1.Message += " (only after the calls before it)"
				f1.Raw = "script:\n" + tail(renderScript(chunk[:hi]), 20) + "\n" + f1.Raw
			}
			seen[defectKey(f1, c.Label)], seen[defectKey(f, c.Label)] = true, true
			st.Runs = append(st.Runs, r1)
			fails = append(fails, f1)
		}
		if len(todo) > 0 {
			st.Notes = append(st.Notes, fmt.Sprintf("%s: stopped with %d calls not swept (%d failures, %d runs)", fs.SQLName, len(todo), len(fails), scripts))
		}
		if dups > 0 {
			st.Notes = append(st.Notes, fmt.Sprintf("%s: %d more inputs hit an already reported defect", fs.SQLName, dups))
		}
		st.Failures = append(st.Failures, fails...)
		st.Notes = append(st.Notes, fmt.Sprintf("%s (nArg %d): %d calls in %d sanitized runs, %d failures, %s",
			fs.SQLName, fs.NArg, len(calls), scripts, len(fails), time.Since(start).Round(time.Millisecond)))
		for i, s := range inconclusive {
			if i == 3 {
				st.Notes = append(st.Notes, fmt.Sprintf("... %d more inconclusive runs", len(inconclusive)-3))
				break
			}
			st.Notes = append(st.Notes, "inconclusive: "+s)
		}
	}
	return st
}
