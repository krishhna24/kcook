package index

import (
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func extractSrc(t *testing.T, src string) ([]Symbol, []Ref) {
	t.Helper()
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	pf, err := p.Parse(File{Path: "edge.c", Lang: LangC}, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	syms, refs, err := Extract(pf, ScanGuards(pf.Src))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.ID != NewSymbolID(s.File, s.Kind, s.Name, s.NameOffset) {
			t.Errorf("%s %s: non-canonical ID", s.Kind, s.Name)
		}
		if got := src[s.NameOffset : s.NameOffset+len(s.Name)]; got != s.Name {
			t.Errorf("%s %s: NameOffset %d points at %q", s.Kind, s.Name, s.NameOffset, got)
		}
	}
	return syms, refs
}

func kinds(syms []Symbol) map[string][]SymbolKind {
	m := map[string][]SymbolKind{}
	for _, s := range syms {
		m[s.Name] = append(m[s.Name], s.Kind)
	}
	return m
}

func mustSym(t *testing.T, syms []Symbol, name string, kind SymbolKind) Symbol {
	t.Helper()
	s, ok := findSymbol(syms, "edge.c", name, kind)
	if !ok {
		t.Fatalf("missing %s %s; have %v", kind, name, kinds(syms))
	}
	return s
}

func refSet(refs []Ref, from SymbolID) map[string]RefKind {
	m := map[string]RefKind{}
	for _, r := range refs {
		if r.From == from {
			m[string(r.Kind)+":"+r.ToName] = r.Kind
		}
	}
	return m
}

func TestExtractDeclaratorShapes(t *testing.T) {
	syms, _ := extractSrc(t, `
static char **twoStars(int a){ return 0; }
void (*signal(int s, void (*h)(int)))(int);
void (*xFoo)(int);
void *(*xAlloc)(void*, int) = 0;
char *f(int), g;
int arr[10];
int old(a, b) int a; char *b; { return a; }
DECLARE_FN(viaMacro){ return 1; }
`)
	want := map[string][]SymbolKind{
		"twoStars": {KindFunc},
		"signal":   {KindProto},
		"xFoo":     {KindGlobal},
		"xAlloc":   {KindGlobal},
		"f":        {KindProto},
		"g":        {KindGlobal},
		"arr":      {KindGlobal},
		"old":      {KindFunc},
		"viaMacro": {KindFunc},
	}
	if got := kinds(syms); !reflect.DeepEqual(got, want) {
		t.Errorf("symbols = %v\nwant      %v", got, want)
	}
	if s := mustSym(t, syms, "twoStars", KindFunc); !s.Static || s.Signature != "static char **twoStars(int a)" {
		t.Errorf("twoStars: static=%v sig=%q", s.Static, s.Signature)
	}
	if s := mustSym(t, syms, "f", KindProto); s.Signature != "char *f(int)" {
		t.Errorf("multi-declarator proto sig = %q, want only its own declarator", s.Signature)
	}
	if s := mustSym(t, syms, "old", KindFunc); s.Signature != "int old(a, b) int a; char *b;" {
		t.Errorf("K&R sig = %q", s.Signature)
	}
	if s := mustSym(t, syms, "signal", KindProto); s.Signature != "void (*signal(int s, void (*h)(int)))(int)" {
		t.Errorf("signal sig = %q", s.Signature)
	}
}

func TestExtractStructsAndTypedefs(t *testing.T) {
	syms, _ := extractSrc(t, `
typedef struct X { int a; } X, *PX;
typedef void (*cb)(int);
typedef struct Fwd Fwd;
static struct Y { int b; } y = {1}, *py;
struct Z { int c; };
struct NoBody *pNoBody;
`)
	want := map[string][]SymbolKind{
		"X":       {KindStruct, KindTypedef},
		"PX":      {KindTypedef},
		"cb":      {KindTypedef},
		"Fwd":     {KindTypedef},
		"Y":       {KindStruct},
		"y":       {KindGlobal},
		"py":      {KindGlobal},
		"Z":       {KindStruct},
		"pNoBody": {KindGlobal},
	}
	if got := kinds(syms); !reflect.DeepEqual(got, want) {
		t.Errorf("symbols = %v\nwant      %v", got, want)
	}
	if !mustSym(t, syms, "py", KindGlobal).Static {
		t.Errorf("py should be static")
	}
	if mustSym(t, syms, "Y", KindStruct).Static {
		t.Errorf("struct tags have no linkage: Y must not be Static")
	}
	if s := mustSym(t, syms, "Z", KindStruct); s.StartLine != 6 || s.EndLine != 6 {
		t.Errorf("Z lines = %d-%d", s.StartLine, s.EndLine)
	}
}

func TestExtractMacros(t *testing.T) {
	syms, _ := extractSrc(t, "#define A 1\n#define B(x) \\\n  ((x)+1)\n#define EMPTY\nint after;\n")
	a, b, e := mustSym(t, syms, "A", KindMacro), mustSym(t, syms, "B", KindMacro), mustSym(t, syms, "EMPTY", KindMacro)
	if a.StartLine != 1 || a.EndLine != 1 {
		t.Errorf("A lines = %d-%d, want 1-1", a.StartLine, a.EndLine)
	}
	if b.StartLine != 2 || b.EndLine != 3 {
		t.Errorf("B lines = %d-%d, want 2-3 (continued line)", b.StartLine, b.EndLine)
	}
	if e.StartLine != 4 || e.EndLine != 4 {
		t.Errorf("EMPTY lines = %d-%d, want 4-4", e.StartLine, e.EndLine)
	}
	if a.Signature != "" || a.Static {
		t.Errorf("macros have no signature or linkage: %+v", a)
	}
}

func TestExtractUnexpandedMacroDeclarations(t *testing.T) {
	syms, _ := extractSrc(t, `
SQLITE_API int SQLITE_STDCALL sqlite3_open(const char*);
SQLITE_PRIVATE void *sqlite3Malloc(u64);
`)
	got := kinds(syms)
	if _, ok := got["int"]; ok {
		t.Errorf("keyword must not become a symbol: %v", got)
	}
	if !reflect.DeepEqual(got["sqlite3_open"], []SymbolKind{KindProto}) ||
		!reflect.DeepEqual(got["sqlite3Malloc"], []SymbolKind{KindProto}) {
		t.Errorf("symbols = %v", got)
	}
}

func TestExtractExternCAndTopLevelError(t *testing.T) {
	syms, refs := extractSrc(t, `#ifdef __cplusplus
extern "C" {
#endif
int api(void);
static int helperA(void){ return 0; }
#ifdef __cplusplus
}
#endif
extern "C" { int z; }
#ifdef SQLITE_ENABLE_X
void guarded(void){ helperA(); }
#endif
`)
	want := map[string][]SymbolKind{
		"api":     {KindProto},
		"helperA": {KindFunc},
		"z":       {KindGlobal},
		"guarded": {KindFunc},
	}
	if got := kinds(syms); !reflect.DeepEqual(got, want) {
		t.Errorf("symbols = %v\nwant      %v", got, want)
	}
	g := mustSym(t, syms, "guarded", KindFunc)
	if !reflect.DeepEqual(g.Guards, []string{"SQLITE_ENABLE_X"}) {
		t.Errorf("guarded Guards = %q", g.Guards)
	}
	if _, ok := refSet(refs, g.ID)["call:helperA"]; !ok {
		t.Errorf("guarded should call helperA: %v", refSet(refs, g.ID))
	}
}

func TestExtractRefsThroughErrorNodes(t *testing.T) {
	syms, refs := extractSrc(t, `
void reg(void){
  static FuncDef a[] = {
    FUNCTION(one, 1, 0, 0, oneFunc),
#ifdef SQLITE_ENABLE_TWO
    FUNCTION(two, 1, 0, 0, twoFunc),
#endif
    WAGGREGATE(sum, 1, 0, 0, sumStep, sumFinal, sumFinal, 0, 0),
  };
  insert(a);
}
`)
	r := refSet(refs, mustSym(t, syms, "reg", KindFunc).ID)
	for _, k := range []string{
		"call:FUNCTION", "call:WAGGREGATE", "call:insert", "type:FuncDef",
		"ident:oneFunc", "ident:twoFunc", "ident:sumStep", "ident:sumFinal",
	} {
		if _, ok := r[k]; !ok {
			t.Errorf("missing ref %s; have %v", k, r)
		}
	}
}

func TestExtractRefKinds(t *testing.T) {
	syms, refs := extractSrc(t, `int body(Arg *pArg){
  struct Q *q = 0;
  T t;
  int n = sizeof(struct R);
  f(f);
  foo(a)(b);
  q->field = n;
  goto L;
L:
  f(0);
  return E;
}
`)
	b := mustSym(t, syms, "body", KindFunc)
	got := refSet(refs, b.ID)
	for _, k := range []string{
		"type:Q", "type:R", "type:T", "call:f", "ident:f", "call:foo",
		"ident:a", "ident:b", "ident:q", "ident:n", "ident:E",
	} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing ref %s", k)
		}
	}
	for _, k := range []string{"ident:field", "ident:L", "ident:foo", "type:Arg", "ident:pArg", "ident:body"} {
		if _, ok := got[k]; ok {
			t.Errorf("unexpected ref %s (fields, labels, call targets, and the signature are not body refs)", k)
		}
	}
	for _, r := range refs {
		if r.ToName == "f" && r.Kind == RefCall && r.Line != 5 {
			t.Errorf("dedupe must keep the smallest line: f call at line %d", r.Line)
		}
		if r.File != "edge.c" {
			t.Errorf("ref File = %q", r.File)
		}
	}
}

func TestExtractDegenerateInput(t *testing.T) {
	for _, src := range []string{"", "\n", "}}}{{{", "int f(", "#if X\nvoid g(void){\n#else\nvoid g(int){\n#endif\n}\n"} {
		syms, refs := extractSrc(t, src)
		_, _ = syms, refs
	}
}

func TestExtractConcurrent(t *testing.T) {
	want, _ := extractFixture(t)
	srcs := map[string][]byte{}
	for _, rel := range fixtureFiles {
		b, err := os.ReadFile(filepath.Join(fixtureRoot, rel))
		if err != nil {
			t.Fatal(err)
		}
		srcs[rel] = b
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			p, err := NewParser()
			if err != nil {
				t.Error(err)
				return
			}
			defer p.Close()
			var got []Symbol
			for _, rel := range fixtureFiles {
				pf, err := p.Parse(File{Path: rel, Lang: LangC}, srcs[rel])
				if err != nil {
					t.Error(err)
					return
				}
				s, _, err := Extract(pf, ScanGuards(pf.Src))
				pf.Close()
				if err != nil {
					t.Error(err)
					return
				}
				got = append(got, s...)
			}
			if !reflect.DeepEqual(got, want) {
				t.Error("concurrent Extract gave different symbols")
			}
		})
	}
	wg.Wait()
}
