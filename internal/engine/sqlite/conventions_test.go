package sqlite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

func violations(src string) []engine.Violation {
	var out []engine.Violation
	for _, r := range (Adapter{}).Conventions() {
		out = append(out, r.Check(engine.SourceFile{Path: "src/func.c", Src: []byte(src)})...)
	}
	return out
}

func TestConventions(t *testing.T) {
	const okFunc = `
static void goodFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  sqlite3_result_int(context, 1);
}
`
	tests := []struct {
		name   string
		src    string
		rule   string
		kind   string
		symbol string
		line   int
	}{
		{"registered callback", okFunc + `
static FuncDef aBuiltinFunc[] = {
  FUNCTION(good, 0, 0, 0, goodFunc),
};`, "", "", "", 0},
		{"AGGREGATE trap", okFunc + `
static FuncDef aBuiltinFunc[] = {
  FUNCTION(good, 0, 0, 0, goodFunc),
#ifdef SQLITE_ENABLE_KCOOK
  AGGREGATE(total2, 1, 0, 0, goodFunc, 0),
#endif
};`, "sqlite/registration-macro", "undeclared_identifier", "AGGREGATE", 13},
		{"nested macro calls are not rows", okFunc + `
static FuncDef aBuiltinFunc[] = {
  FUNCTION2(good, 0, 0, 0, goodFunc, SQLITE_FUNC_FLAG(1)),
  { 1, SQLITE_UTF8, 0, 0, goodFunc, 0, 0, 0, "raw", {0} },
};`, "", "", "", 0},
		{"macro in comment or string ignored", okFunc + `
/* AGGREGATE(x, 1, ...) was removed */
static FuncDef aBuiltinFunc[] = {
  FUNCTION(good, 0, 0, 0, goodFunc), /* not AGGREGATE(y) */
};
static const char *z = "AGGREGATE(z)";`, "", "", "", 0},
		{"unregistered callback", okFunc + `
static void forgottenFunc(sqlite3_context *c, int n, sqlite3_value **v){
  sqlite3_result_int(c, n);
}
static void forgottenFunc(sqlite3_context*,int,sqlite3_value**);
static FuncDef aBuiltinFunc[] = {
  FUNCTION(good, 0, 0, 0, goodFunc),
};`, "sqlite/callback-registered", "registration_missing", "forgottenFunc", 10},
		{"callback used through a pointer counts", okFunc + `
static void helperFunc(sqlite3_context *c, int n, sqlite3_value **v){ }
static void (*xHelper)(sqlite3_context*,int,sqlite3_value**) = helperFunc;
static FuncDef aBuiltinFunc[] = { FUNCTION(good, 0, 0, 0, goodFunc) };`, "", "", "", 0},
		{"token-pasted window callbacks count", `
static void row_numberStepFunc(sqlite3_context *c, int n, sqlite3_value **v){ }
static FuncDef aWindowFuncs[] = {
  WINDOWFUNCX(row_number, 0, 0),
};`, "", "", "", 0},
		{"non-static callback", `
void publicFunc(sqlite3_context *c, int n, sqlite3_value **v){ }
static FuncDef aBuiltinFunc[] = { FUNCTION(pub, 0, 0, 0, publicFunc) };`, "sqlite/callback-static", "compliance", "publicFunc", 2},
		{"raw malloc", okFunc + `
static void *grab(int n){ return malloc(n); }
static FuncDef aBuiltinFunc[] = { FUNCTION(good, 0, 0, 0, goodFunc) };`, "sqlite/no-raw-malloc", "compliance", "malloc", 10},
		{"sqlite3_free and p->free are fine", okFunc + `
static void rel(void *p, struct V *v){ sqlite3_free(p); v->free(p); }
static FuncDef aBuiltinFunc[] = { FUNCTION(good, 0, 0, 0, goodFunc) };`, "", "", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := violations(tt.src)
			if tt.rule == "" {
				if len(vs) != 0 {
					t.Fatalf("want no violations, got %+v", vs)
				}
				return
			}
			if len(vs) != 1 {
				t.Fatalf("want 1 violation, got %+v", vs)
			}
			v := vs[0]
			if v.Rule != tt.rule || v.Kind != tt.kind || v.Symbol != tt.symbol || v.Line != tt.line || v.File != "src/func.c" {
				t.Errorf("got %+v, want rule=%s kind=%s symbol=%s line=%d", v, tt.rule, tt.kind, tt.symbol, tt.line)
			}
		})
	}
}

func TestBlankCommentsAndStrings(t *testing.T) {
	src := "a /* b\nc */ d \"e\\\"f\" 'g' // h\ni"
	got := string(blankCommentsAndStrings([]byte(src)))
	want := "a     \n     d \"    \" ' '     \ni"
	if got != want || len(got) != len(src) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestValidatorCommands(t *testing.T) {
	snip := engine.Workspace{Src: "/x/snippets"}
	if steps := (Adapter{}).BuildSteps(snip); steps != nil {
		t.Errorf("a non-SQLite tree has no build: %+v", steps)
	}
	if steps := (Adapter{}).SyntaxPrep(snip); steps != nil {
		t.Errorf("a non-SQLite tree needs no prep: %+v", steps)
	}
	c := (Adapter{}).SyntaxCheck(snip, "good.c")
	if c.Argv[1] != "-fsyntax-only" || c.Argv[len(c.Argv)-1] != "/x/snippets/good.c" || c.Dir != "/x/snippets" {
		t.Errorf("syntax: %+v", c)
	}
	if _, ok := (Adapter{}).SQLCommand(engine.Workspace{Src: "/x", Build: t.TempDir()}, "/tmp", "SELECT 1"); ok {
		t.Error("no shell built yet: SQLCommand must report ok=false")
	}
}

func TestFeatureFlags(t *testing.T) {
	mk := filepath.Join(t.TempDir(), "Makefile")
	writeFile(t, mk, "X = 1\nOPT_FEATURE_FLAGS = -DSQLITE_ENABLE_FTS5 -DSQLITE_THREADSAFE=1 $(OPTIONS)\n")
	if got := strings.Join(featureFlags(mk), " "); got != "-DSQLITE_ENABLE_FTS5 -DSQLITE_THREADSAFE=1" {
		t.Errorf("got %q", got)
	}
}

func TestConventionsSQLite(t *testing.T) {
	root := os.Getenv("KCOOK_SQLITE_SRC")
	if root == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite source checkout")
	}
	strict := map[string]bool{"src/func.c": true, "src/date.c": true, "src/json.c": true, "src/window.c": true}
	files, _ := filepath.Glob(filepath.Join(root, "src", "*.c"))
	total := map[string]int{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rel := "src/" + filepath.Base(f)
		for _, r := range (Adapter{}).Conventions() {
			vs := r.Check(engine.SourceFile{Path: rel, Src: src})
			total[r.ID()] += len(vs)
			if strict[rel] && (r.ID() == "sqlite/registration-macro" || r.ID() == "sqlite/callback-registered") {
				for _, v := range vs {
					t.Errorf("false positive on unmodified SQLite: %+v", v)
				}
			}
		}
	}
	t.Logf("baseline violations over %d src/*.c files: %v", len(files), total)
}
