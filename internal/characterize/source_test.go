package characterize

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
)

func TestSourceLines(t *testing.T) {
	src := NewDirSource(charRoot)
	got, err := src.Lines(hdr, 15, 16)
	if err != nil || got != "#define SQLITE_NULL 5\n#define SQLITE_BLOB 4" {
		t.Errorf("Lines = %q, %v", got, err)
	}
	if _, err := src.Lines(hdr, 40, 99); err == nil {
		t.Error("out of range should fail")
	}
	if _, err := src.Lines("nope.c", 1, 1); err == nil {
		t.Error("missing file should fail")
	}
}

func TestSourceEstimateTokens(t *testing.T) {
	for in, want := range map[string]int{"": 0, "a": 1, "abcd": 1, "abcde": 2, strings.Repeat("x", 400): 100} {
		if got := EstimateTokens(in); got != want {
			t.Errorf("EstimateTokens(%d bytes) = %d, want %d", len(in), got, want)
		}
	}
}

func TestFixtureSanity(t *testing.T) {
	f := loadFixture(t)
	for _, s := range f.ix.Symbols {
		text, err := SymbolText(f.src, s)
		if err != nil {
			t.Fatalf("%s:%s: %v", s.File, s.Name, err)
		}
		lines := strings.Split(text, "\n")
		last := strings.TrimSpace(lines[len(lines)-1])
		switch s.Kind {
		case index.KindFunc, index.KindStruct:
			if last != "}" && last != "};" {
				t.Errorf("%s:%s ends with %q, want a closing brace (EndLine %d stale?)", s.File, s.Name, last, s.EndLine)
			}
		default:
			if s.StartLine != s.EndLine {
				t.Errorf("%s:%s should be one line", s.File, s.Name)
			}
		}
		if s.Kind == index.KindFunc {
			joined := strings.NewReplacer("( ", "(", " )", ")").Replace(strings.Join(strings.Fields(text), " "))
			if !strings.Contains(joined, s.Signature) {
				t.Errorf("%s:%s: signature %q not found in source", s.File, s.Name, s.Signature)
			}
		}
	}
	for _, e := range f.ix.Edges {
		if _, ok := f.ix.Symbol(e.From); !ok {
			t.Errorf("edge from unknown %s", e.From)
		}
		if _, ok := f.ix.Symbol(e.To); !ok {
			t.Errorf("edge to unknown %s", e.To)
		}
	}
	if n := len(f.ix.Lookup("dateFunc")); n != 2 {
		t.Errorf("fixture must have two dateFunc statics, has %d", n)
	}
}

func TestFixtureMatchesAdapter(t *testing.T) {
	f := loadFixture(t)
	got, err := sqlite.Adapter{}.Registrations(f.ix)
	if err != nil {
		t.Fatal(err)
	}
	guardsWork := len(index.ScanGuards([]byte("int x;\n"))) == 1
	if !guardsWork {
		t.Log("ScanGuards is still a stub (M1 task 1.4): not comparing guards")
	}
	if len(got) != len(f.regs) {
		t.Fatalf("adapter found %d rows, fixture lists %d", len(got), len(f.regs))
	}
	for i, want := range f.regs {
		g := got[i]
		if g.SQLName != want.SQLName || g.Macro != want.Macro || g.Table != want.Table || g.File != want.File ||
			g.Line != want.Line || g.NArg != want.NArg || !g.NArgOK || !reflect.DeepEqual(g.Callbacks, want.Callbacks) {
			t.Errorf("row %d: adapter %+v\nfixture %+v", i, g, want)
		}
		if guardsWork && !reflect.DeepEqual(nilIfEmpty(g.Guards), nilIfEmpty(want.Guards)) {
			t.Errorf("row %d (%s): guards %q, fixture %q", i, g.SQLName, g.Guards, want.Guards)
		}
	}
}

func TestFixtureMatchesM1(t *testing.T) {
	ix, err := index.Build(context.Background(), charRoot, index.Options{})
	if err != nil {
		t.Skipf("index.Build: %v (M1 not finished; nothing to compare)", err)
	}
	f := loadFixture(t)
	key := func(s index.Symbol) string { return s.File + ":" + string(s.Kind) + ":" + s.Name }
	want, have := map[string]bool{}, map[string]bool{}
	for _, s := range f.ix.Symbols {
		want[key(s)] = true
	}
	for _, s := range ix.Symbols {
		have[key(s)] = true
	}
	for _, k := range sortedKeys(want) {
		if !have[k] {
			t.Logf("M1 lacks symbol %s", k)
		}
	}
	for _, k := range sortedKeys(have) {
		if !want[k] {
			t.Logf("M1 has extra symbol %s", k)
		}
	}
	ek := func(x *index.Index, e index.Edge) string {
		a, _ := x.Symbol(e.From)
		b, _ := x.Symbol(e.To)
		return a.File + ":" + a.Name + " -> " + b.File + ":" + b.Name
	}
	we, he := map[string]bool{}, map[string]bool{}
	for _, e := range f.ix.Edges {
		we[ek(f.ix, e)] = true
	}
	for _, e := range ix.Edges {
		he[ek(ix, e)] = true
	}
	for _, k := range sortedKeys(we) {
		if !he[k] {
			t.Logf("M1 lacks edge %s", k)
		}
	}
	for _, k := range sortedKeys(he) {
		if !we[k] {
			t.Logf("M1 has extra edge %s", k)
		}
	}
}

func TestSourceCategoryOf(t *testing.T) {
	for macro, want := range map[string]Category{
		"FUNCTION": Scalar, "PURE_DATE": Scalar, "JFUNCTION": Scalar,
		"WAGGREGATE": Aggregate, "WINDOWFUNCX": Window, "AGGREGATE": "",
	} {
		if got := CategoryOf(engine.Registration{Macro: macro}); got != want {
			t.Errorf("CategoryOf(%s) = %q, want %q", macro, got, want)
		}
	}
}

func nilIfEmpty(xs []string) []string {
	if len(xs) == 0 {
		return nil
	}
	return xs
}

func notImplemented(t *testing.T, err error, task string) {
	t.Helper()
	if errors.Is(err, ErrNotImplemented) {
		t.Fatalf("%v: implement %s", err, task)
	}
	if err != nil {
		t.Fatal(err)
	}
}
