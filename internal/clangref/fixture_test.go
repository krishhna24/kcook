package clangref

import (
	"context"
	"os/exec"
	"slices"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

const fixtures = "../../testdata/clangref"

func needClang(t *testing.T) string {
	t.Helper()
	c := clangPath(Options{})
	if _, err := exec.LookPath(c); err != nil {
		t.Skipf("no clang (%s): %v", c, err)
	}
	return c
}

func fixtureGraph(t *testing.T) *Graph {
	t.Helper()
	g, err := Extract(context.Background(), needClang(t), fixtures, []string{"a.c", "b.c", "amalg.c"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func hasEdge(g *Graph, from, fromFile, to, toFile string, class Class) *Edge {
	for _, i := range g.Funcs(from, fromFile) {
		for _, e := range g.Out(i) {
			t := g.Symbols[e.To]
			if t.Name == to && (toFile == "" || t.File == toFile) && e.Class == class {
				return &e
			}
		}
	}
	for i, s := range g.Symbols {
		if s.Name == from && s.Kind == index.KindGlobal && (fromFile == "" || s.File == fromFile) {
			for _, e := range g.Out(i) {
				t := g.Symbols[e.To]
				if t.Name == to && (toFile == "" || t.File == toFile) && e.Class == class {
					return &e
				}
			}
		}
	}
	return nil
}

func TestFixtureSameNamedStatics(t *testing.T) {
	g := fixtureGraph(t)
	a, b := g.Funcs("helper", "a.c"), g.Funcs("helper", "b.c")
	if len(a) != 1 || len(b) != 1 || a[0] == b[0] {
		t.Fatalf("helper defs a=%v b=%v", a, b)
	}
	if !g.Symbols[a[0]].Static || g.Symbols[a[0]].Line != 3 {
		t.Errorf("a.c helper = %+v", g.Symbols[a[0]])
	}
	if _, err := g.GroundTruth("helper", TruthOptions{}); err == nil {
		t.Error("GroundTruth(helper) without File should be ambiguous")
	}
	if hasEdge(g, "other", "b.c", "helper", "b.c", ClassCall) == nil {
		t.Error("other -> b.c:helper missing")
	}
	if hasEdge(g, "other", "b.c", "helper", "a.c", ClassCall) != nil {
		t.Error("other -> a.c:helper must not exist")
	}
	if e := hasEdge(g, "other", "b.c", "shared", "", ClassCall); e == nil {
		t.Error("other -> shared missing")
	}
}

func TestFixtureMacrosAndPointers(t *testing.T) {
	g := fixtureGraph(t)
	e := hasEdge(g, "shared", "a.c", "helper", "a.c", ClassMacroCall)
	if e == nil || e.Macro != "CALL_HELPER" || e.MacroBody == 0 {
		t.Errorf("shared -> helper via macro body: %+v", e)
	}
	if hasEdge(g, "shared", "a.c", "helper", "a.c", ClassCall) != nil {
		t.Error("helper is only called from macro bodies in shared")
	}
	if hasEdge(g, "shared", "a.c", "CALL_HELPER", "common.h", ClassMacro) == nil {
		t.Error("shared -> CALL_HELPER macro site missing")
	}
	if hasEdge(g, "shared", "a.c", "TWICE", "common.h", ClassMacro) == nil {
		t.Error("shared -> TWICE macro site missing")
	}
	if hasEdge(g, "shared", "a.c", "counter", "a.c", ClassGlobal) == nil {
		t.Error("shared -> counter global missing")
	}
	fp := hasEdge(g, "table", "a.c", "cbA", "a.c", ClassFnPtr)
	if fp == nil || fp.Macro != "WRAP" || fp.MacroArg == 0 {
		t.Errorf("table -> cbA fnptr via WRAP arg: %+v", fp)
	}
	if hasEdge(g, "local", "b.c", "cbB", "b.c", ClassFnPtr) == nil {
		t.Error("local -> cbB fnptr missing")
	}
	if hasEdge(g, "reg", "b.c", "local", "b.c", ClassGlobal) == nil {
		t.Error("reg -> local (static local) missing")
	}
	for _, want := range []struct {
		name string
		kind index.SymbolKind
	}{{"Thing", index.KindTypedef}, {"Thing", index.KindStruct}} {
		found := false
		for _, i := range g.Funcs("useThing", "a.c") {
			for _, e := range g.Out(i) {
				s := g.Symbols[e.To]
				found = found || e.Class == ClassType && s.Name == want.name && s.Kind == want.kind
			}
		}
		if !found {
			t.Errorf("useThing -> %s %s missing", want.kind, want.name)
		}
	}
	if len(g.Funcs("dead", "")) != 0 {
		t.Error("#if 0 code must not be extracted")
	}
}

func TestFixtureLineMapping(t *testing.T) {
	g := fixtureGraph(t)
	one, two := g.Funcs("one", "src/one.c"), g.Funcs("two", "src/two.c")
	if len(one) != 1 || len(two) != 1 {
		t.Fatalf("one=%v two=%v; symbols: %v", one, two, g.Lookup("one"))
	}
	s := g.Symbols[two[0]]
	if s.Line != 2 || s.EndLine != 4 {
		t.Errorf("two at %d-%d, want 2-4", s.Line, s.EndLine)
	}
	if want := index.NewSymbolID("src/two.c", index.KindFunc, "two", 14); s.ID != want || s.NameOffset != 14 {
		t.Errorf("two ID %s off %d, want %s off 14", s.ID, s.NameOffset, want)
	}
	gt, err := g.GroundTruth("two", TruthOptions{})
	if err != nil || !slices.Equal(Names(gt), []string{"one"}) || gt[0].File != "src/one.c" {
		t.Errorf("GroundTruth(two) = %v, %v", gt, err)
	}
}

func TestFixtureComparePR(t *testing.T) {
	g := fixtureGraph(t)
	other := []OtherEdge{
		{From: SymRef{"other", "b.c", 7}, To: SymRef{"helper", "b.c", 3}, Kind: index.RefCall},
		{From: SymRef{"other", "b.c", 7}, To: SymRef{"helper", "a.c", 3}, Kind: index.RefCall},
		{From: SymRef{"shared", "a.c", 7}, To: SymRef{"counter", "a.c", 5}, Kind: index.RefIdent},
		{From: SymRef{"dead", "a.c", 20}, To: SymRef{"helper", "a.c", 3}, Kind: index.RefCall},
	}
	rep := ComparePR(other, g, CompareOptions{})
	call := rep.ByKind[index.RefCall]
	if call.Other != 2 || call.Correct != 1 || call.Precision != 0.5 {
		t.Errorf("call PR = %+v", call)
	}
	if rep.Unmapped != 1 {
		t.Errorf("unmapped = %d, want 1 (dead)", rep.Unmapped)
	}
	if mc := rep.ByClass[ClassMacroCall]; mc.Ref == 0 || mc.Found != 0 {
		t.Errorf("macro-call recall = %+v", mc)
	}
	if id := rep.ByKind[index.RefIdent]; id.Correct != 1 || id.Ref < 1 {
		t.Errorf("ident PR = %+v", id)
	}
}

func TestSkippedBranches(t *testing.T) {
	f := newSrcFile([]byte("a\n#if X\nb\n#else\nc\n#endif\n/*\n#if 0\n*/\nd\n#ifdef Y\n#define Z 1\n#endif\n"))
	got := skippedBranches(f, map[int]bool{1: true, 5: true, 10: true, 12: true})
	if !slices.Equal(got, []Range{{3, 3}}) {
		t.Errorf("got %v", got)
	}
}

func TestQualTypeNames(t *testing.T) {
	var got []string
	qualTypeNames("const struct Foo *(*)(sqlite3_value **, unsigned int, enum E)", func(n string, tag bool) {
		if tag {
			n = "tag:" + n
		}
		got = append(got, n)
	})
	if want := []string{"tag:Foo", "sqlite3_value", "tag:E"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
