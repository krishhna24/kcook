package bench

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const miniSrc = `#include "sqliteInt.h"

static void helperFunc(int);

/*
** Implementation of the twice() function.
*/
static void twiceFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const char *z = "}{";   /* a { in a comment */
  sqlite3_result_int(context, 2*sqlite3_value_int(argv[0]));
}

static void
onceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  helperFunc(1);
}

#ifndef SQLITE_OMIT_WINDOWFUNC
static void twiceInverse(sqlite3_context *context, int argc, sqlite3_value **argv){
  if( argc ){ return; }
}
#else
# define twiceInverse 0
#endif

static void helperFunc(int x){ (void)x; }

void sqlite3RegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(once,               1, 0, 0, onceFunc         ),
    FUNCTION(twice,              1, 0, 0, twiceFunc        ),
    FUNCTION(twice,              2, 0, 0, twiceFunc        ),
    WAGGREGATE(twice_agg, 1, 0, 0, twiceFunc, twiceFunc,
        twiceFunc, twiceInverse, 0),
  };
}
`

func TestFindFunc(t *testing.T) {
	src := []byte(miniSrc)
	d, err := FindFunc(src, "twiceFunc")
	if err != nil {
		t.Fatal(err)
	}
	def := string(src[d.Def.Start:d.Def.End])
	if !strings.HasPrefix(def, "static void twiceFunc(") || !strings.HasSuffix(def, "}\n") {
		t.Errorf("definition span wrong:\n%s", def)
	}
	if doc := string(src[d.Doc.Start:d.Doc.End]); !strings.Contains(doc, "twice() function") {
		t.Errorf("doc span wrong: %q", doc)
	}
	d, err = FindFunc(src, "onceFunc")
	if err != nil {
		t.Fatal(err)
	}
	if def := string(src[d.Def.Start:d.Def.End]); !strings.HasPrefix(def, "static void\nonceFunc(") {
		t.Errorf("own-line name: %q", def)
	}
	d, err = FindFunc(src, "helperFunc")
	if err != nil {
		t.Fatal(err)
	}
	if def := string(src[d.Def.Start:d.Def.End]); !strings.Contains(def, "(void)x") {
		t.Errorf("found prototype instead of definition: %q", def)
	}
	if _, err := FindFunc(src, "nosuchFunc"); err == nil {
		t.Error("found a function that does not exist")
	}
}

func TestRegistrations(t *testing.T) {
	src := []byte(miniSrc)
	regs := FindRegistrations(src, "twice")
	if len(regs) != 2 {
		t.Fatalf("want 2 registrations of twice, got %d", len(regs))
	}
	agg := FindRegistrations(src, "twice_agg")
	if len(agg) != 1 || agg[0].Macro != "WAGGREGATE" || len(agg[0].Args) != 9 {
		t.Fatalf("multi-line WAGGREGATE parsed wrong: %+v", agg)
	}
	if got := string(src[agg[0].Span.Start:agg[0].Span.End]); strings.Count(got, "\n") != 2 {
		t.Errorf("registration span should cover both lines: %q", got)
	}
}

func TestMeasureAndClassify(t *testing.T) {
	src := []byte(miniSrc)
	st, err := MeasureCallbacks(src, []string{"onceFunc"})
	if err != nil {
		t.Fatal(err)
	}
	if st.LOC != 1 || !slices.Equal(st.Deps, []string{"helperFunc"}) {
		t.Errorf("onceFunc: %+v", st)
	}
	st, _ = MeasureCallbacks(src, []string{"twiceFunc"})
	if st.LOC != 2 || len(st.Deps) != 0 {
		t.Errorf("twiceFunc: %+v", st)
	}
	deps := func(n int) []string { return make([]string, n) }
	for _, c := range []struct {
		st   CallbackStats
		want Difficulty
	}{
		{CallbackStats{LOC: EasyMaxLOC, Deps: deps(EasyMaxDeps)}, Easy},
		{CallbackStats{LOC: EasyMaxLOC + 1}, Medium},
		{CallbackStats{LOC: 1, Deps: deps(EasyMaxDeps + 1)}, Medium},
		{CallbackStats{LOC: HardMinLOC}, Medium},
		{CallbackStats{LOC: HardMinLOC + 1}, Hard},
		{CallbackStats{LOC: 1, Deps: deps(HardMinDeps)}, Hard},
		{CallbackStats{LOC: 1, Deps: deps(HardMinDeps - 1)}, Medium},
	} {
		if got := ClassifyDifficulty(c.st); got != c.want {
			t.Errorf("LOC=%d deps=%d: got %s, want %s", c.st.LOC, len(c.st.Deps), got, c.want)
		}
	}
}

func TestMaskRemove(t *testing.T) {
	src := []byte(miniSrc)
	orig := bytes.Clone(src)
	spec := MaskSpec{File: "src/mini.c", Callbacks: []string{"twiceFunc", "twiceInverse"}, Registrations: []string{"twice", "twice_agg"}}
	res, err := Mask(spec, src, MaskRemove)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, orig) {
		t.Fatal("Mask modified its input")
	}
	again, _ := Mask(spec, src, MaskRemove)
	if !bytes.Equal(again.Masked, res.Masked) || again.Diff != res.Diff {
		t.Fatal("Mask is not deterministic")
	}
	m := string(res.Masked)
	for _, gone := range []string{"twiceFunc", "twiceInverse", "twice()", "FUNCTION(twice,", "twice_agg"} {
		if strings.Contains(m, gone) {
			t.Errorf("%q still present after masking", gone)
		}
	}
	for _, kept := range []string{"onceFunc", "helperFunc(int x)", "static void helperFunc(int);", "FUNCTION(once,", "#ifndef SQLITE_OMIT_WINDOWFUNC"} {
		if !strings.Contains(m, kept) {
			t.Errorf("%q removed but should be kept", kept)
		}
	}
	if d := Dangling(res.Masked, spec.Callbacks); len(d) != 0 {
		t.Errorf("dangling: %v", d)
	}
	var kinds []string
	for _, r := range res.Removals {
		kinds = append(kinds, r.What+":"+r.Name)
	}
	want := []string{"function:twiceFunc", "function:twiceInverse", "fallback-define:twiceInverse", "registration:twice", "registration:twice", "registration:twice_agg"}
	if !slices.Equal(kinds, want) {
		t.Errorf("removals %v, want %v", kinds, want)
	}
	if r := res.Removals[0]; r.StartLine != 5 || r.EndLine != 15 {
		t.Errorf("twiceFunc removal lines %d-%d, want 5-15 (doc comment included)", r.StartLine, r.EndLine)
	}
	checkDiff(t, spec.File, src, res)
}

func TestMaskStub(t *testing.T) {
	src := []byte(miniSrc)
	spec := MaskSpec{File: "src/mini.c", Callbacks: []string{"onceFunc"}, Registrations: []string{"once"}}
	res, err := Mask(spec, src, MaskStub)
	if err != nil {
		t.Fatal(err)
	}
	m := string(res.Masked)
	if !strings.Contains(m, "onceFunc(sqlite3_context *context, int argc, sqlite3_value **argv)"+StubBody) {
		t.Errorf("stub not in place:\n%s", m)
	}
	if !strings.Contains(m, "FUNCTION(once,") {
		t.Error("stub mode must keep the registration")
	}
	if strings.Contains(m, "helperFunc(1)") {
		t.Error("body not removed")
	}
	checkDiff(t, spec.File, src, res)
}

func TestMaskErrors(t *testing.T) {
	src := []byte(miniSrc)
	if _, err := Mask(MaskSpec{File: "f", Callbacks: []string{"nope"}, Registrations: []string{"once"}}, src, MaskRemove); err == nil {
		t.Error("missing callback accepted")
	}
	if _, err := Mask(MaskSpec{File: "f", Callbacks: []string{"onceFunc"}, Registrations: []string{"nope"}}, src, MaskRemove); err == nil {
		t.Error("missing registration accepted")
	}
	if _, err := Mask(MaskSpec{File: "f", Callbacks: []string{"onceFunc"}, Registrations: []string{"once"}}, src, "bogus"); err == nil {
		t.Error("unknown mode accepted")
	}
	res, err := Mask(MaskSpec{File: "f", Callbacks: []string{"twiceFunc"}, Registrations: []string{"twice"}}, src, MaskRemove)
	if err != nil {
		t.Fatal(err)
	}
	if d := Dangling(res.Masked, []string{"twiceFunc"}); !slices.Equal(d, []string{"twiceFunc"}) {
		t.Errorf("dangling reference not reported: %v", d)
	}
}

func checkDiff(t *testing.T, file string, src []byte, res *MaskResult) {
	t.Helper()
	if !strings.HasPrefix(res.Diff, "--- a/"+file+"\n+++ b/"+file+"\n@@ ") {
		t.Fatalf("diff header wrong:\n%s", res.Diff)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found; diff not applied")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m.diff"), []byte(res.Diff), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(git, "apply", "--unidiff-zero", "m.diff")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s\n%s", err, out, res.Diff)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, res.Masked) {
		t.Errorf("applied diff differs from Masked\n%s", res.Diff)
	}
}

func TestMaskRealTree(t *testing.T) {
	tree := srcTree(t)
	for _, kind := range []string{"masked", "contamination"} {
		s, err := LoadSuite(filepath.Join(suiteDir, kind+".json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, tk := range s.Tasks {
			src, err := os.ReadFile(filepath.Join(tree, tk.Mask.File))
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []MaskMode{MaskRemove, MaskStub} {
				if mode == MaskStub && len(tk.Mask.Callbacks) == 0 {
					continue
				}
				res, err := Mask(*tk.Mask, src, mode)
				if err != nil {
					t.Errorf("%s %s: %v", tk.ID, mode, err)
					continue
				}
				t.Run(tk.ID+"/"+string(mode), func(t *testing.T) { checkDiff(t, tk.Mask.File, src, res) })
			}
		}
	}
}

func TestDocAboveTrailingComment(t *testing.T) {
	src := []byte("#ifndef X\nint a;\n#endif /* X */\nstatic void f(void){}\n/*\n** Doc.\n*/\nstatic void g(void){}\n")
	f := bytes.Index(src, []byte("static void f"))
	if sp := docAbove(src, f); sp.Start != f {
		t.Errorf("f: trailing #endif comment taken as doc comment: %q", src[sp.Start:sp.End])
	}
	g := bytes.Index(src, []byte("static void g"))
	if sp := docAbove(src, g); string(src[sp.Start:sp.End]) != "/*\n** Doc.\n*/\n" {
		t.Errorf("g: doc comment = %q", src[sp.Start:sp.End])
	}
}
