package sqlite

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

const amalg = `/* header line 1 */
/************** Begin file sqliteInt.h ***************************************/
int sqliteInt_line1;
/************** Include os.h in the middle of sqliteInt.h ********************/
/************** Begin file os.h **********************************************/
int os_line1;
int os_line2;
/************** End of os.h **************************************************/
/************** Continuing where we left off in sqliteInt.h ******************/
int sqliteInt_line3;
/************** End of sqliteInt.h *******************************************/
/************** Begin file func.c ********************************************/
/* func.c line 1 */
/************** Include sqliteInt.h in the middle of func.c ******************/
/* func.c line 3 */
SQLITE_PRIVATE void f(void);
/************** End of func.c ************************************************/
`

func TestMapAmalgamationLine(t *testing.T) {
	tests := []struct {
		n    int
		file string
		line int
		ok   bool
	}{
		{1, "", 0, false},
		{2, "", 0, false},
		{3, "sqliteInt.h", 1, true},
		{4, "sqliteInt.h", 2, true},
		{6, "os.h", 1, true},
		{7, "os.h", 2, true},
		{9, "", 0, false},
		{10, "sqliteInt.h", 3, true},
		{13, "func.c", 1, true},
		{14, "func.c", 2, true},
		{15, "func.c", 3, true},
		{16, "func.c", 4, true},
		{99, "", 0, false},
	}
	for _, tc := range tests {
		f, l, ok := MapAmalgamationLine(strings.NewReader(amalg), tc.n)
		if f != tc.file || l != tc.line || ok != tc.ok {
			t.Errorf("line %d: got %s:%d %v, want %s:%d %v", tc.n, f, l, ok, tc.file, tc.line, tc.ok)
		}
	}
}

func fakeBuild(t *testing.T) engine.Workspace {
	t.Helper()
	root := t.TempDir()
	src, build := filepath.Join(root, "src-tree"), filepath.Join(root, "build")
	if err := os.MkdirAll(filepath.Join(src, "ext", "misc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "src", "sqlite.h.in"), "")
	writeFile(t, filepath.Join(src, "src", "func.c"), "")
	writeFile(t, filepath.Join(build, "Makefile"), "OPT_FEATURE_FLAGS = -DSQLITE_ENABLE_PERCENTILE $(OPTIONS)\n"+
		"SHELL_OPT ?= -DSQLITE_DQS=0 -DSQLITE_ENABLE_OFFSET_SQL_FUNC\nLDFLAGS.zlib = -lz\nLDFLAGS.math = -lm\nLDFLAGS.pthread = \n")
	writeFile(t, filepath.Join(build, "sqlite3.c"), amalg)
	writeFile(t, filepath.Join(build, "shell.c"), "int main(void){return 0;}\n")
	writeFile(t, filepath.Join(build, "sqlite3.h"), "")
	return engine.Workspace{Src: src, Build: build}
}

func TestSanitizerStepsAndCache(t *testing.T) {
	t.Setenv("KCOOK_CACHE_DIR", t.TempDir())
	ws := fakeBuild(t)
	cmds, writable, why := Adapter{}.SanitizerSteps(ws)
	if why != "" {
		t.Fatal(why)
	}
	var names []string
	for _, c := range cmds {
		names = append(names, c.Name)
	}
	want := "sanitize-cc sqlite3.c,sanitize-cache sqlite3.c,sanitize-cc shell.c,sanitize-cache shell.c,sanitize-link"
	if strings.Join(names, ",") != want {
		t.Fatalf("steps %v, want %s", names, want)
	}
	cc := strings.Join(cmds[0].Argv, " ")
	for _, f := range []string{
		"-fsanitize=address,undefined", "-fno-sanitize-recover=undefined", "-fno-omit-frame-pointer",
		"-DSQLITE_DEBUG=1", "-DSQLITE_OMIT_LOOKASIDE=1", "-DSQLITE_ENABLE_PERCENTILE", "-DSQLITE_ENABLE_OFFSET_SQL_FUNC",
		"-D_HAVE_SQLITE_CONFIG_H", "-I" + ws.Build,
	} {
		if !strings.Contains(cc, f) {
			t.Errorf("compile lacks %s: %s", f, cc)
		}
	}
	if strings.Contains(cc, "$(OPTIONS)") {
		t.Error("make reference leaked into argv")
	}
	link := strings.Join(cmds[len(cmds)-1].Argv, " ")
	if !strings.Contains(link, "-o "+SanitizedShell(ws)) || !strings.HasSuffix(link, "-lz -lm") {
		t.Errorf("link: %s", link)
	}
	if len(writable) != 2 || writable[0] != filepath.Join(ws.Build, "sanitize") || writable[1] != SanitizeCacheDir() {
		t.Errorf("writable %v", writable)
	}

	dst := cmds[3].Argv[len(cmds[3].Argv)-1]
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ws2 := fakeBuild(t)
	if err := os.WriteFile(filepath.Join(ws2.Build, "sqlite3.c"), []byte(amalg+"/* changed */\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmds2, _, _ := Adapter{}.SanitizerSteps(ws2)
	names = nil
	for _, c := range cmds2 {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "sanitize-cc sqlite3.c,sanitize-cache sqlite3.c,sanitize-link" {
		t.Errorf("second candidate steps %v", names)
	}
	if l := cmds2[len(cmds2)-1].Argv; !hasArg(l, dst) {
		t.Errorf("link does not use the cached shell object: %v", l)
	}

	if err := os.Remove(filepath.Join(ws.Build, "sqlite3.c")); err != nil {
		t.Fatal(err)
	}
	if c, _, why := (Adapter{}).SanitizerSteps(ws); len(c) != 0 || !strings.Contains(why, "sqlite3.c") {
		t.Errorf("unbuilt tree: %v %q", c, why)
	}
}

func hasArg(xs []string, s string) bool {
	return slices.Contains(xs, s)
}

func TestScriptCommandAndLocation(t *testing.T) {
	ws := fakeBuild(t)
	if _, ok := (Adapter{}).ScriptCommand(ws, t.TempDir(), "SELECT 1;", true); ok {
		t.Error("sanitized shell does not exist yet")
	}
	shell := SanitizedShell(ws)
	writeFile(t, shell, "")
	cmd, ok := Adapter{}.ScriptCommand(ws, "/d", "SELECT 1;", true)
	if !ok || cmd.Argv[0] != shell || hasArg(cmd.Argv, "-bail") || len(cmd.Env) == 0 || cmd.Stdin != "SELECT 1;" {
		t.Errorf("script command %+v", cmd)
	}
	rel, ln, ok := Adapter{}.SourceLocation(ws, "/elsewhere/build/sqlite3.c", 15)
	if !ok || rel != "src/func.c" || ln != 3 {
		t.Errorf("location %s:%d %v", rel, ln, ok)
	}
	if rel, _, ok := (Adapter{}).SourceLocation(ws, "/x/sqlite3.c", 6); !ok || rel != "os.h" {
		t.Errorf("header not in src: %s %v", rel, ok)
	}
}

func TestShape(t *testing.T) {
	tests := []struct {
		r    engine.Registration
		want engine.FunctionShape
	}{
		{
			engine.Registration{SQLName: "instr", Macro: "FUNCTION", NArg: 2, NArgOK: true, Callbacks: map[string]string{"xFunc": "instrFunc"}},
			engine.FunctionShape{SQLName: "instr", NArg: 2, Deterministic: true},
		},
		{
			engine.Registration{SQLName: "random", Macro: "VFUNCTION", NArg: 0, NArgOK: true, Callbacks: map[string]string{"xFunc": "randomFunc"}},
			engine.FunctionShape{SQLName: "random", NArg: 0},
		},
		{
			engine.Registration{SQLName: "printf", Macro: "FUNCTION", NArgRaw: "SQLITE_MAX_ARGS"},
			engine.FunctionShape{SQLName: "printf", NArg: -1, Deterministic: true},
		},
		{
			engine.Registration{
				SQLName: "sum", Macro: "WAGGREGATE", NArg: 1, NArgOK: true,
				Callbacks: map[string]string{"xStep": "sumStep", "xFinal": "sumFinalize", "xValue": "sumFinalize", "xInverse": "sumInverse"},
			},
			engine.FunctionShape{SQLName: "sum", NArg: 1, Aggregate: true, Window: true, Inverse: true},
		},
		{
			engine.Registration{
				SQLName: "min", Macro: "WAGGREGATE", NArg: 1, NArgOK: true,
				Callbacks: map[string]string{"xStep": "minmaxStep", "xInverse": "0"},
			},
			engine.FunctionShape{SQLName: "min", NArg: 1, Aggregate: true, Window: true},
		},
		{
			engine.Registration{
				SQLName: "ntile", Macro: "WINDOWFUNCALL", NArg: 1, NArgOK: true,
				Callbacks: map[string]string{"xStep": "ntileStepFunc", "xInverse": "ntileInvFunc"},
			},
			engine.FunctionShape{SQLName: "ntile", NArg: 1, Window: true, WindowOnly: true, Inverse: true},
		},
	}
	for _, tc := range tests {
		if got := Shape(tc.r); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.r.SQLName, got, tc.want)
		}
	}
}
