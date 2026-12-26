package clangref

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func sqliteGraph(t *testing.T) (*Graph, Options) {
	t.Helper()
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("KCOOK_SQLITE_SRC not set")
	}
	needClang(t)
	cache := os.Getenv("KCOOK_CLANGREF_CACHE")
	if cache == "" {
		root, _ := filepath.Abs("../..")
		cache = filepath.Join(root, ".kcook", "clangref")
	}
	opt := SQLiteOptions(src, cache)
	opt.Log = testLog{t}
	start := time.Now()
	g, err := Build(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Build: %v (from cache: %v)", time.Since(start), g.Stats.FromCache)
	return g, opt
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func names(t *testing.T, g *Graph, fn, file string, classes []Class) []string {
	t.Helper()
	gt, err := g.GroundTruth(fn, TruthOptions{File: file, Classes: classes})
	if err != nil {
		t.Fatal(err)
	}
	return Names(gt)
}

func TestSQLiteKnownFacts(t *testing.T) {
	g, opt := sqliteGraph(t)

	calls := names(t, g, "instrFunc", "src/func.c", nil)
	for _, want := range []string{"sqlite3_value_type", "sqlite3_result_int"} {
		if !slices.Contains(calls, want) {
			t.Errorf("instrFunc callees %v lack %s", calls, want)
		}
	}
	instr := g.Funcs("instrFunc", "src/func.c")
	if len(instr) != 1 || g.Symbols[instr[0]].Line != 247 || !g.Symbols[instr[0]].Static {
		t.Fatalf("instrFunc symbol: %v", g.Lookup("instrFunc"))
	}
	if g.Symbols[instr[0]].ID == "" {
		t.Error("instrFunc has no index-compatible ID")
	}

	var found *Edge
	for i, s := range g.Symbols {
		if s.Name == "aBuiltinFunc" && s.File == "src/func.c" && s.Local {
			for _, e := range g.Out(i) {
				if e.To == instr[0] && e.Class == ClassFnPtr {
					found = &e
				}
			}
		}
	}
	if found == nil {
		t.Fatal("aBuiltinFunc -> instrFunc fnptr edge missing")
	}
	t.Logf("aBuiltinFunc -> instrFunc: %+v", *found)
	if found.Macro == "" || found.MacroArg == 0 {
		t.Errorf("expected the registration to come through a FuncDef macro argument: %+v", *found)
	}

	core, ext := g.Funcs("percentStep", "src/func.c"), g.Funcs("percentStep", "ext/misc/percentile.c")
	if len(core) != 1 || len(ext) != 1 || core[0] == ext[0] {
		t.Fatalf("percentStep: core=%v ext=%v (%v)", core, ext, g.Lookup("percentStep"))
	}
	if g.Symbols[core[0]].ID == g.Symbols[ext[0]].ID {
		t.Error("the two percentStep definitions share an ID")
	}
	if _, err := g.GroundTruth("percentStep", TruthOptions{}); err == nil {
		t.Error("percentStep without a file must be ambiguous")
	}
	coreCalls := names(t, g, "percentStep", "src/func.c", nil)
	extCalls := names(t, g, "percentStep", "ext/misc/percentile.c", nil)
	if slices.Equal(coreCalls, extCalls) {
		t.Errorf("percentStep call sets should differ: %v", coreCalls)
	}
	t.Logf("percentStep core: %v", coreCalls)
	t.Logf("percentStep ext:  %v", extCalls)

	if in, known := g.IsInactive("src/func.c", 247); !known || in {
		t.Errorf("instrFunc line: inactive=%v known=%v", in, known)
	}

	st := g.Stats
	t.Logf("flags (%d): %s", len(g.Flags), strings.Join(g.Flags, " "))
	t.Logf("clang: %s; TUs: %v", g.Clang, g.TUs)
	t.Logf("generate %v, clang+decode %v, inactive %v, AST %d bytes (%.2f GB)", st.Generate, st.Clang, st.Inactive, st.ASTBytes, float64(st.ASTBytes)/1e9)
	t.Logf("functions %d, protos/externals %d, globals %d, types %d, macros %d, edges %d", st.Functions, st.Protos, st.Globals, st.Types, st.Macros, st.Edges)
	for _, c := range AllClasses {
		t.Logf("  edges %-12s %d", c, st.EdgesByClass[c])
	}
	nInactive, files := 0, 0
	for _, rs := range g.Inactive {
		files++
		for _, r := range rs {
			nInactive += r.End - r.Start + 1
		}
	}
	t.Logf("inactive: %d lines in %d files", nInactive, files)

	start := time.Now()
	g2, err := Build(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	if !g2.Stats.FromCache || len(g2.Edges) != len(g.Edges) {
		t.Errorf("second Build: fromCache=%v edges %d vs %d", g2.Stats.FromCache, len(g2.Edges), len(g.Edges))
	}
	t.Logf("warm Build (tree hash + cache load): %v", time.Since(start))
}

func TestSQLiteBenchGroundTruth(t *testing.T) {
	g, _ := sqliteGraph(t)
	truth, err := g.BenchTruth(BenchFuncs)
	if err != nil {
		t.Fatal(err)
	}
	for _, ft := range truth {
		t.Log(ft)
	}
}
