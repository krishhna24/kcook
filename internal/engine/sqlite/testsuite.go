package sqlite

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/csrc"
	"github.com/krishhna24/kcook/internal/engine"
)

var _ engine.TestSuite = Adapter{}

const (
	testfixtureTimeout = 10 * time.Minute
	testFileTimeout    = 5 * time.Minute
)

const TestDirEnv = "KCOOK_SQLITE_TESTDIR"

const progressFile = "testfixture-progress.txt"

func (Adapter) HarnessSteps(ws engine.Workspace) ([]engine.Command, string) {
	if ws.Build == "" || !isSQLiteTree(ws.Src) {
		return nil, "workspace is not a buildable SQLite tree"
	}
	mk, err := os.ReadFile(filepath.Join(ws.Build, "Makefile"))
	if err != nil {
		return nil, "build directory is not configured (no Makefile)"
	}
	if v, ok := makeVar(mk, "HAVE_TCL"); !ok || v != "1" {
		return nil, "build directory was configured without Tcl (HAVE_TCL != 1); " +
			"install tclsh and the Tcl headers (tclConfig.sh) and reconfigure"
	}
	return []engine.Command{{
		Name:    "make testfixture",
		Argv:    []string{"make", "-j" + strconv.Itoa(runtime.NumCPU()), "testfixture"},
		Dir:     ws.Build,
		Timeout: testfixtureTimeout,
	}}, ""
}

func makeVar(mk []byte, name string) (string, bool) {
	for line := range strings.SplitSeq(string(mk), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == name {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func (Adapter) TestCommand(ws engine.Workspace, dir, testFile string) (engine.Command, string) {
	progress := filepath.Join(dir, progressFile)
	return engine.Command{
		Name: "testfixture " + filepath.Base(testFile),
		Argv: []string{
			filepath.Join(ws.Build, "testfixture"), testFile,
			"--verbose=file", "--output=" + progress,
		},
		Dir:     dir,
		Env:     []string{TestDirEnv + "=" + filepath.Join(ws.Src, "test")},
		Timeout: testFileTimeout,
	}, progress
}

var skipTestRE = regexp.MustCompile(`malloc|fault|ioerr|crash|speed|soak|thread|oom|stress|fuzz|busy|shared|mmap|walprot`)

func (Adapter) SelectTests(ws engine.Workspace, base string, changed []string, limit int) engine.TestSelection {
	sel := engine.TestSelection{Rule: fmt.Sprintf(
		"test/*.test files calling a changed SQL function (by number of calls), then test files named after a changed source file; at most %d", limit)}
	testDir := filepath.Join(ws.Src, "test")
	ents, err := os.ReadDir(testDir)
	if err != nil || limit <= 0 {
		return sel
	}
	var tests []string
	for _, e := range ents {
		n := e.Name()
		if strings.HasSuffix(n, ".test") && !skipTestRE.MatchString(n) {
			tests = append(tests, n)
		}
	}
	sort.Slice(tests, func(i, j int) bool { return naturalLess(tests[i], tests[j]) })

	kws := map[string]bool{}
	var stems []string
	for _, f := range changed {
		if !strings.HasSuffix(f, ".c") && !strings.HasSuffix(f, ".h") {
			continue
		}
		stems = append(stems, strings.TrimSuffix(filepath.Base(f), filepath.Ext(f)))
		after, err := os.ReadFile(filepath.Join(ws.Src, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		var before []byte
		if base != "" {
			before, _ = os.ReadFile(filepath.Join(base, filepath.FromSlash(f)))
		}
		for _, k := range changedKeywords(before, after) {
			kws[k] = true
		}
	}
	sel.Keywords = slices.Sorted(maps.Keys(kws))

	picked := map[string]bool{}
	add := func(name string) {
		if len(sel.Files) < limit && !picked[name] {
			picked[name] = true
			sel.Files = append(sel.Files, "test/"+name)
		}
	}
	for _, n := range testsCalling(testDir, tests, sel.Keywords) {
		add(n)
	}
	for _, stem := range stems {
		re := regexp.MustCompile(`^` + regexp.QuoteMeta(stem) + `\d*\.test$`)
		for _, n := range tests {
			if re.MatchString(n) {
				add(n)
			}
		}
	}
	return sel
}

func testsCalling(dir string, tests, keywords []string) []string {
	if len(keywords) == 0 {
		return nil
	}
	alts := make([]string, len(keywords))
	lowered := make([][]byte, len(keywords))
	for i, k := range keywords {
		alts[i] = regexp.QuoteMeta(k)
		lowered[i] = []byte(strings.ToLower(k))
	}
	callRE := regexp.MustCompile(`(?i)\b(?:` + strings.Join(alts, "|") + `)\s*\(`)
	type hit struct {
		name  string
		calls int
	}
	var hits []hit
	for _, n := range tests {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		lower := bytes.ToLower(b)
		if !slices.ContainsFunc(lowered, func(k []byte) bool { return bytes.Contains(lower, k) }) {
			continue
		}
		calls := 0
		for line := range bytes.SplitSeq(b, []byte("\n")) {
			if callRE.Match(line) {
				calls++
			}
		}
		if calls > 0 {
			hits = append(hits, hit{n, calls})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].calls > hits[j].calls })
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = h.name
	}
	return names
}

func naturalLess(a, b string) bool {
	sa, na := splitNum(a)
	sb, nb := splitNum(b)
	if sa != sb {
		return sa < sb
	}
	return na < nb
}

func splitNum(s string) (string, int) {
	s = strings.TrimSuffix(s, ".test")
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	n, _ := strconv.Atoi(s[i:])
	return s[:i], n
}

var funcDefStartRE = regexp.MustCompile(`(?m)^(?:[A-Za-z_][\w \t\*]*?[ \t\*])?([A-Za-z_]\w*)[ \t]*\(`)

type cFunc struct {
	name     string
	from, to int
}

func funcDefs(clean []byte) []cFunc {
	var out []cFunc
	for _, m := range funcDefStartRE.FindAllSubmatchIndex(clean, -1) {
		name := string(clean[m[2]:m[3]])
		switch name {
		case "if", "while", "for", "switch", "return", "sizeof", "defined":
			continue
		}
		rparen := matchClose(clean, m[1]-1, '(', ')')
		if rparen < 0 {
			continue
		}
		i := rparen + 1
		for i < len(clean) && isSpace(clean[i]) {
			i++
		}
		if i >= len(clean) || clean[i] != '{' {
			continue
		}
		end := matchClose(clean, i, '{', '}')
		if end < 0 {
			continue
		}
		out = append(out, cFunc{name: name, from: csrc.LineOf(clean, m[0]), to: csrc.LineOf(clean, end)})
	}
	return out
}

func matchClose(b []byte, open int, o, c byte) int {
	depth := 0
	for i := open; i < len(b); i++ {
		switch b[i] {
		case o:
			depth++
		case c:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func rowArgs(clean []byte, off int) []string {
	open := bytes.IndexByte(clean[off:], '(')
	if open < 0 {
		return nil
	}
	open += off
	end := matchClose(clean, open, '(', ')')
	if end < 0 {
		return nil
	}
	var args []string
	depth, start := 0, open+1
	for i := open + 1; i < end; i++ {
		switch clean[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(string(clean[start:i])))
				start = i + 1
			}
		}
	}
	return append(args, strings.TrimSpace(string(clean[start:end])))
}

func callbacksOf(r tableRow, args []string) []string {
	lay, ok := layouts[r.macro]
	if !ok {
		return nil
	}
	var cbs []string
	for _, idx := range lay.callbacks {
		if idx < len(args) {
			cbs = append(cbs, args[idx])
		}
	}
	cbs = slices.AppendSeq(cbs, maps.Values(lay.fixed))
	for _, suffix := range lay.pasted {
		cbs = append(cbs, r.firstArg+suffix)
	}
	return cbs
}

func changedKeywords(before, after []byte) []string {
	added := addedLines(csrc.SplitLines(before), csrc.SplitLines(after))
	if len(added) == 0 {
		return nil
	}
	clean := blankCommentsAndStrings(after)
	rows := funcDefRows(clean)
	sqlNames := map[string][]string{}
	kws := map[string]bool{}
	rowLines := map[int]bool{}
	for _, r := range rows {
		from, to := csrc.LineOf(clean, r.off), csrc.LineOf(clean, r.off)
		if open := bytes.IndexByte(clean[r.off:], '('); open >= 0 {
			if end := matchClose(clean, r.off+open, '(', ')'); end >= 0 {
				to = csrc.LineOf(clean, end)
			}
		}
		rowAdded := false
		for l := from; l <= to; l++ {
			rowLines[l] = true
			rowAdded = rowAdded || added[l]
		}
		name := r.firstArg
		if !csrc.IsIdent(name) {
			continue
		}
		if rowAdded {
			kws[name] = true
		}
		for _, cb := range callbacksOf(r, rowArgs(clean, r.off)) {
			sqlNames[cb] = append(sqlNames[cb], name)
		}
	}
	for _, f := range funcDefs(clean) {
		touched := false
		for l := f.from; l <= f.to && !touched; l++ {
			touched = added[l] && !rowLines[l]
		}
		if !touched {
			continue
		}
		if names := sqlNames[f.name]; len(names) > 0 {
			for _, n := range names {
				kws[n] = true
			}
		} else {
			kws[f.name] = true
		}
	}
	return slices.Sorted(maps.Keys(kws))
}

func addedLines(a, b []string) map[int]bool {
	matched := make([]bool, len(b))
	patience(a, b, 0, len(a), 0, len(b), matched)
	out := map[int]bool{}
	for i, m := range matched {
		if !m {
			out[i+1] = true
		}
	}
	return out
}

func patience(a, b []string, aLo, aHi, bLo, bHi int, matched []bool) {
	for aLo < aHi && bLo < bHi && a[aLo] == b[bLo] {
		matched[bLo] = true
		aLo, bLo = aLo+1, bLo+1
	}
	for aLo < aHi && bLo < bHi && a[aHi-1] == b[bHi-1] {
		matched[bHi-1] = true
		aHi, bHi = aHi-1, bHi-1
	}
	if aLo == aHi || bLo == bHi {
		return
	}
	type pos struct{ n, at int }
	ca, cb := map[string]pos{}, map[string]pos{}
	for i := aLo; i < aHi; i++ {
		p := ca[a[i]]
		ca[a[i]] = pos{p.n + 1, i}
	}
	for j := bLo; j < bHi; j++ {
		p := cb[b[j]]
		cb[b[j]] = pos{p.n + 1, j}
	}
	type pair struct{ i, j int }
	var pairs []pair
	for j := bLo; j < bHi; j++ {
		if pa, pb := ca[b[j]], cb[b[j]]; pa.n == 1 && pb.n == 1 {
			pairs = append(pairs, pair{pa.at, j})
		}
	}
	if len(pairs) == 0 {
		return
	}
	var tails []int
	prev := make([]int, len(pairs))
	for k, p := range pairs {
		lo := sort.Search(len(tails), func(x int) bool { return pairs[tails[x]].i >= p.i })
		if lo > 0 {
			prev[k] = tails[lo-1]
		} else {
			prev[k] = -1
		}
		if lo == len(tails) {
			tails = append(tails, k)
		} else {
			tails[lo] = k
		}
	}
	lis := make([]pair, len(tails))
	for k, x := len(tails)-1, tails[len(tails)-1]; k >= 0; k, x = k-1, prev[x] {
		lis[k] = pairs[x]
	}
	pa, pb := aLo, bLo
	for _, p := range lis {
		patience(a, b, pa, p.i, pb, p.j, matched)
		matched[p.j] = true
		pa, pb = p.i+1, p.j+1
	}
	patience(a, b, pa, aHi, pb, bHi, matched)
}
