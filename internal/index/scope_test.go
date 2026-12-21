package index

import (
	"reflect"
	"testing"
)

func localRefs(t *testing.T, syms []Symbol, refs []Ref, from string) map[string]bool {
	t.Helper()
	id := mustSym(t, syms, from, KindFunc).ID
	m := map[string]bool{}
	for _, r := range refs {
		if r.From == id {
			m[string(r.Kind)+":"+r.ToName] = r.Local
		}
	}
	return m
}

func TestExtractLocals(t *testing.T) {
	syms, refs := extractSrc(t, `
int p; int n; int g; typedef int T;
int helper(int);
static int f(int argc, char **argv){
  int p = argc;              /* local p, its use below too */
  extern int g;              /* the global g */
  int helper(int);           /* a local prototype names the global */
  for(int i=0; i<p; i++){ n += i; }
  { int n = 1; p += n; }     /* n is local only in this block */
  int (*xCmp)(void*, int k); /* k is a prototype-scope parameter */
  { typedef char T; T c = 0; (void)c; }
  T t = 0;
  return helper(p) + g + argv[0][0] + k + t;
}
`)
	got := localRefs(t, syms, refs, "f")
	want := map[string]bool{
		"ident:argc": true, "ident:argv": true, "ident:p": true, "ident:i": true,
		"ident:n":     false,
		"ident:g":     false,
		"call:helper": false,
		"ident:xCmp":  true,
		"ident:k":     false,
		"ident:c":     true,
		"ident:t":     true,
		"type:T":      false,
	}
	for k, w := range want {
		if l, ok := got[k]; !ok || l != w {
			t.Errorf("%s: Local=%v (present %v), want %v", k, l, ok, w)
		}
	}

	edges, _ := Resolve(syms, refs)
	gp := mustSym(t, syms, "p", KindGlobal).ID
	for _, e := range edges {
		if e.To == gp {
			t.Errorf("local p resolved to the global p")
		}
	}
}

func TestExtractErrorRecovery(t *testing.T) {
	syms, _ := extractSrc(t, `
static SQLITE_WSD struct Mem0Global {
  int nearlyFull;
} mem0 = { 0 };
int sqlite3MallocMutex(void){ return mem0.nearlyFull; }
void sqlite3_free(void *p){ (void)p; }
`)
	k := kinds(syms)
	if !reflect.DeepEqual(k["sqlite3MallocMutex"], []SymbolKind{KindFunc}) || !reflect.DeepEqual(k["sqlite3_free"], []SymbolKind{KindFunc}) {
		t.Errorf("functions after the broken struct: %v", k)
	}
	if _, ok := findSymbol(syms, "edge.c", "Mem0Global", KindFunc); ok {
		t.Errorf("struct Mem0Global must not become a function")
	}

	syms, refs := extractSrc(t, `
int outer(int x){
#if A
  if( x ){
#else
  if( !x ){
#endif
    x++;
  }
  return x;
}

int inner(void){ return later(); }
`)
	outer := mustSym(t, syms, "outer", KindFunc)
	inner := mustSym(t, syms, "inner", KindFunc)
	if outer.EndLine >= inner.StartLine {
		t.Errorf("outer ends at %d, inner starts at %d", outer.EndLine, inner.StartLine)
	}
	for _, r := range refs {
		if r.ToName == "later" && r.From != inner.ID {
			t.Errorf("later() attributed to the wrong function")
		}
	}
}

func TestScanBody(t *testing.T) {
	src := []byte(`(int a)
{
  /* } */ char *s = "}"; char c = '}';
#if X
  if( a ){
#else
  if( !a ){
#endif
  }
} trailing`)
	open, end, ok := scanBody(src, 0)
	if !ok || src[open] != '{' || string(src[end:]) != "} trailing" {
		t.Errorf("scanBody = %d %d %v", open, end, ok)
	}
	if _, _, ok := scanBody([]byte("(int a); int b(void){}"), 0); ok {
		t.Error("a prototype has no body")
	}
}

func TestIncludeGraph(t *testing.T) {
	incs := ScanIncludes([]byte("#include \"a.h\"\n# include <stdio.h>\n#include MACRO\n  #  include \"sub/b.h\" /* c */\n#include \"gen.h\"\n"))
	want := []Include{{"a.h", false, 1}, {"stdio.h", true, 2}, {"sub/b.h", false, 4}, {"gen.h", false, 5}}
	if !reflect.DeepEqual(incs, want) {
		t.Fatalf("ScanIncludes = %+v", incs)
	}
	files := []string{"src/x.c", "src/a.h", "src/sub/b.h", "inc/c.h", "ext/one/c.h", "ext/one/y.c", "tool/z.c"}
	g := BuildIncludeGraph(files, map[string][]Include{
		"src/x.c":     incs,
		"src/sub/b.h": {{Path: "c.h"}},
		"ext/one/y.c": {{Path: "c.h"}},
		"tool/z.c":    {{Path: "b.h"}},
		"src/a.h":     {{Path: "x.c"}},
	}, []string{"inc"})
	for f, want := range map[string][]string{
		"src/x.c": {"src/a.h", "src/sub/b.h"}, "src/sub/b.h": {"inc/c.h"},
		"ext/one/y.c": {"ext/one/c.h"}, "tool/z.c": {"src/sub/b.h"},
	} {
		if !reflect.DeepEqual(g.Edges[f], want) {
			t.Errorf("Edges[%s] = %v, want %v", f, g.Edges[f], want)
		}
	}
	tu := g.TU("src/x.c")
	if tu.Complete || !tu.Visible["inc/c.h"] || tu.Visible["ext/one/c.h"] {
		t.Errorf("TU(src/x.c) = %+v (gen.h is missing: incomplete)", tu)
	}
	if !g.TU("tool/z.c").Complete {
		t.Error("TU(tool/z.c) should be complete")
	}
}

func TestResolveScoped(t *testing.T) {
	sym := func(file, name string, kind SymbolKind, static, extern bool, line int) Symbol {
		s := Symbol{Name: name, Kind: kind, File: file, StartLine: line, Static: static, Extern: extern}
		s.ID = NewSymbolID(file, kind, name, line)
		return s
	}
	syms := []Symbol{
		sym("a.c", "caller", KindFunc, false, false, 1),
		sym("api.h", "api", KindProto, false, false, 1),
		sym("lib/api.c", "api", KindFunc, false, false, 1),
		sym("other/api.c", "api", KindFunc, false, false, 1),
		sym("inl.h", "fast", KindFunc, true, false, 1),
		sym("b.c", "fast", KindFunc, true, false, 1),
		sym("types.h", "u8", KindTypedef, false, false, 1),
		sym("unrelated.c", "i64", KindTypedef, false, false, 1),
		sym("api.h", "counter", KindGlobal, false, true, 2),
		sym("lib/api.c", "counter", KindGlobal, false, false, 2),
		sym("ext.h", "ext_only", KindMacro, false, false, 1),
		sym("b.c", "b_global", KindGlobal, false, false, 3),
	}
	byName := func(file, name string) SymbolID {
		for _, s := range syms {
			if s.File == file && s.Name == name {
				return s.ID
			}
		}
		t.Fatalf("no %s in %s", name, file)
		return ""
	}
	g := BuildIncludeGraph([]string{"a.c", "api.h", "lib/api.c", "other/api.c", "inl.h", "b.c", "types.h", "unrelated.c", "ext.h"},
		map[string][]Include{"a.c": {{Path: "api.h"}, {Path: "inl.h"}, {Path: "types.h"}}}, nil)
	from := byName("a.c", "caller")
	ref := func(name string, kind RefKind) Ref { return Ref{From: from, ToName: name, Kind: kind, File: "a.c"} }
	edges, unresolved := ResolveScoped(syms, []Ref{
		ref("api", RefCall), ref("fast", RefCall), ref("u8", RefType), ref("i64", RefType),
		ref("counter", RefIdent), ref("ext_only", RefIdent), ref("b_global", RefIdent),
	}, g)
	got := map[string]SymbolID{}
	for _, e := range edges {
		for _, s := range syms {
			if s.ID == e.To {
				got[s.Name] = e.To
			}
		}
	}
	for name, want := range map[string]SymbolID{
		"api":     byName("lib/api.c", "api"),
		"fast":    byName("inl.h", "fast"),
		"u8":      byName("types.h", "u8"),
		"counter": byName("lib/api.c", "counter"),
	} {
		if got[name] != want {
			t.Errorf("%s resolved to %v, want %v", name, got[name], want)
		}
	}
	var un []string
	for _, r := range unresolved {
		un = append(un, r.ToName)
	}
	if want := []string{"i64", "ext_only", "b_global"}; !reflect.DeepEqual(un, want) {
		t.Errorf("unresolved = %v, want %v", un, want)
	}
	edges, _ = Resolve(syms, []Ref{ref("i64", RefType), ref("fast", RefCall)})
	if len(edges) != 1 || edges[0].To != byName("unrelated.c", "i64") {
		t.Errorf("unscoped edges = %+v", edges)
	}
}
