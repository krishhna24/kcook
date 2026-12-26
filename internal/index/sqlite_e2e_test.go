package index_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/clangref"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
)

func sqliteIndex(t *testing.T, opts index.Options) *index.Index {
	t.Helper()
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("KCOOK_SQLITE_SRC not set")
	}
	start := time.Now()
	ix, err := index.Build(context.Background(), src, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("index.Build: %v, %d files, %d symbols, %d edges, %d unresolved",
		time.Since(start).Round(time.Millisecond), len(ix.Files), len(ix.Symbols), len(ix.Edges), len(ix.Unresolved))
	return ix
}

func funcDef(t *testing.T, ix *index.Index, name, file string) index.Symbol {
	t.Helper()
	var out []index.Symbol
	for _, s := range ix.Lookup(name) {
		if s.Kind == index.KindFunc && s.File == file {
			out = append(out, s)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%s in %s: %d definitions (%v)", name, file, len(out), ix.Lookup(name))
	}
	return out[0]
}

func targets(ix *index.Index, id index.SymbolID, kind index.RefKind) []string {
	var out []string
	for _, e := range ix.Graph.Out(id) {
		if s, ok := ix.Symbol(e.To); ok && e.Kind == kind {
			out = append(out, s.Name+"@"+s.File)
		}
	}
	return out
}

func TestSQLiteIndexFacts(t *testing.T) {
	ix := sqliteIndex(t, index.Options{})

	regs, err := sqlite.Adapter{}.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	if len(regs) != 194 {
		t.Errorf("registrations = %d, want 194", len(regs))
	}
	var instrCB string
	for _, r := range regs {
		if r.SQLName == "instr" {
			instrCB = r.Callbacks["xFunc"]
		}
	}
	if instrCB != "instrFunc" {
		t.Fatalf("instr xFunc = %q, want instrFunc", instrCB)
	}

	instr := funcDef(t, ix, "instrFunc", "src/func.c")
	if !instr.Static || instr.StartLine != 247 {
		t.Errorf("instrFunc: static=%v line=%d", instr.Static, instr.StartLine)
	}
	calls := targets(ix, instr.ID, index.RefCall)
	for _, want := range []string{
		"sqlite3_value_type@src/vdbeapi.c", "sqlite3_value_text@src/vdbeapi.c",
		"sqlite3_value_blob@src/vdbeapi.c", "sqlite3_result_int@src/vdbeapi.c",
	} {
		if !slices.Contains(calls, want) {
			t.Errorf("instrFunc calls %v lack %s", calls, want)
		}
	}
	for _, e := range ix.Graph.Out(instr.ID) {
		if s, _ := ix.Symbol(e.To); s.Name == "argc" || s.Name == "argv" || s.Name == "context" {
			t.Errorf("instrFunc has an edge to its parameter %s (%s)", s.Name, s.File)
		}
	}
	reg := funcDef(t, ix, "sqlite3RegisterBuiltinFunctions", "src/func.c")
	if d := ix.Graph.Neighborhood(instr.ID, 1, index.In).Dist[reg.ID]; d != 1 {
		t.Errorf("sqlite3RegisterBuiltinFunctions should register instrFunc (In distance 1), got %d", d)
	}
	two := ix.Graph.Neighborhood(instr.ID, 2, index.Out)
	vt := funcDef(t, ix, "sqlite3_value_type", "src/vdbeapi.c")
	if two.Dist[vt.ID] != 1 || len(two.Dist) < 20 {
		t.Errorf("2-hop neighborhood of instrFunc: %d symbols, sqlite3_value_type at %d", len(two.Dist), two.Dist[vt.ID])
	}

	n := 0
	for _, s := range ix.Symbols {
		if s.File == "src/malloc.c" && s.Kind == index.KindFunc {
			n++
		}
	}
	if n < 45 {
		t.Errorf("src/malloc.c has %d function definitions, want >= 45", n)
	}
	unhex := funcDef(t, ix, "unhexFunc", "src/func.c")
	if c := targets(ix, unhex.ID, index.RefCall); !slices.Contains(c, "sqlite3_free@src/malloc.c") {
		t.Errorf("unhexFunc should call sqlite3_free in src/malloc.c, calls %v", c)
	}

	core, ext := funcDef(t, ix, "percentStep", "src/func.c"), funcDef(t, ix, "percentStep", "ext/misc/percentile.c")
	if ix.Graph.Neighborhood(core.ID, 1, index.In).Dist[reg.ID] != 1 {
		t.Error("func.c's percentStep should be used by sqlite3RegisterBuiltinFunctions")
	}
	for _, e := range ix.Graph.In(ext.ID) {
		if s, _ := ix.Symbol(e.From); s.File != "ext/misc/percentile.c" {
			t.Errorf("percentile.c's static percentStep used from %s:%s", s.File, s.Name)
		}
	}
}

func TestSQLiteResolverPR(t *testing.T) {
	if os.Getenv("KCOOK_SKIP_CLANGREF") != "" {
		t.Skip("KCOOK_SKIP_CLANGREF set")
	}
	ix := sqliteIndex(t, index.Options{})
	g := clangGraph(t)
	rep := clangref.ComparePR(clangref.FromIndex(ix), g, compareOptions())
	logPR(t, "scoped", rep)
	attr := clangref.ComparePR(clangref.FromIndex(ix), reattributeLocals(g), compareOptions())
	logPR(t, "scoped, static-local edges attributed to their function", attr)

	floors := []struct {
		rep  clangref.PRReport
		kind index.RefKind
		p, r float64
	}{
		{rep, index.RefCall, 0.98, 0.93},
		{rep, index.RefIdent, 0.62, 0.39},
		{attr, index.RefIdent, 0.97, 0.47},
		{rep, index.RefType, 0.94, 0.26},
		{rep, index.RefMacro, 0.92, 0.86},
	}
	for _, f := range floors {
		pr := f.rep.ByKind[f.kind]
		if pr.Precision < f.p || pr.Recall < f.r {
			t.Errorf("%s: P %.3f R %.3f below floor P %.2f R %.2f", f.kind, pr.Precision, pr.Recall, f.p, f.r)
		}
	}

	agree, total := 0, 0
	var disagree []string
	for _, s := range g.Symbols {
		if s.Kind != index.KindFunc || !s.Defined || s.ID == "" || !strings.HasPrefix(s.File, "src/") ||
			!strings.HasSuffix(s.File, ".c") && !strings.HasSuffix(s.File, ".h") {
			continue
		}
		total++
		if _, ok := ix.Symbol(s.ID); ok {
			agree++
		} else if len(disagree) < 50 {
			disagree = append(disagree, fmt.Sprintf("%s:%d %s", s.File, s.Line, s.Name))
		}
	}
	t.Logf("function IDs in src/: %d of %d agree; first disagreements: %v", agree, total, disagree)
	if total == 0 || agree != total {
		t.Errorf("only %d of %d src/ function IDs agree with clangref", agree, total)
	}
}

func TestSQLiteResolverPRUnscoped(t *testing.T) {
	if os.Getenv("KCOOK_SKIP_CLANGREF") != "" {
		t.Skip("KCOOK_SKIP_CLANGREF set")
	}
	ix := sqliteIndex(t, index.Options{Unscoped: true})
	logPR(t, "unscoped", clangref.ComparePR(clangref.FromIndex(ix), clangGraph(t), compareOptions()))
}

func clangGraph(t *testing.T) *clangref.Graph {
	t.Helper()
	if _, err := exec.LookPath("clang"); err != nil && os.Getenv("KCOOK_CLANG") == "" {
		t.Skip("clang not found")
	}
	cache := os.Getenv("KCOOK_CLANGREF_CACHE")
	if cache == "" {
		root, _ := filepath.Abs("../..")
		cache = filepath.Join(root, ".kcook", "clangref")
	}
	g, err := clangref.Build(context.Background(), clangref.Options{
		Src: os.Getenv("KCOOK_SQLITE_SRC"), CacheDir: cache,
		ExtraTUs: []string{"ext/misc/percentile.c"}, Inactive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func reattributeLocals(g *clangref.Graph) *clangref.Graph {
	type fileFuncs struct{ starts, ends, idx []int }
	funcs := map[string]*fileFuncs{}
	for i, s := range g.Symbols {
		if s.Kind == index.KindFunc && s.Defined {
			f := funcs[s.File]
			if f == nil {
				f = &fileFuncs{}
				funcs[s.File] = f
			}
			f.starts, f.ends, f.idx = append(f.starts, s.StartLine), append(f.ends, s.EndLine), append(f.idx, i)
		}
	}
	owner := func(s clangref.Symbol) int {
		if f := funcs[s.File]; f != nil {
			for k := range f.idx {
				if f.starts[k] <= s.Line && s.Line <= f.ends[k] {
					return f.idx[k]
				}
			}
		}
		return -1
	}
	out := &clangref.Graph{Schema: g.Schema, Src: g.Src, Symbols: g.Symbols, Inactive: g.Inactive, TUs: g.TUs}
	for _, e := range g.Edges {
		if s := g.Symbols[e.From]; s.Local {
			if o := owner(s); o >= 0 {
				e.From = o
			}
		}
		out.Edges = append(out.Edges, e)
	}
	return out
}

func compareOptions() clangref.CompareOptions {
	n, _ := strconv.Atoi(os.Getenv("KCOOK_PR_SAMPLES"))
	return clangref.CompareOptions{Samples: n}
}

func logPR(t *testing.T, label string, rep clangref.PRReport) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d functions in scope, %d unmapped edges\n", label, rep.Scope, rep.Unmapped)
	fmt.Fprintf(&b, "  %-6s %9s %9s %7s %7s %8s\n", "kind", "correct", "found", "P", "R", "inactive")
	for _, k := range []index.RefKind{index.RefCall, index.RefIdent, index.RefType, index.RefMacro} {
		p := rep.ByKind[k]
		fmt.Fprintf(&b, "  %-6s %4d/%-5d %4d/%-5d %7.3f %7.3f %8d\n", k, p.Correct, p.Other, p.Found, p.Ref, p.Precision, p.Recall, p.Inactive)
	}
	for _, c := range clangref.AllClasses {
		p := rep.ByClass[c]
		fmt.Fprintf(&b, "  recall %-12s %5d/%-5d %.3f\n", c, p.Found, p.Ref, p.Recall)
	}
	if os.Getenv("KCOOK_PR_SAMPLES") != "" {
		for _, k := range []index.RefKind{index.RefCall, index.RefIdent, index.RefType, index.RefMacro} {
			fmt.Fprintf(&b, "  %s extra: %v\n  %s missed: %v\n", k, rep.ByKind[k].Extra, k, rep.ByKind[k].Missed)
		}
	}
	t.Log("\n" + b.String())
}
