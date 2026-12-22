package sqlite

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

func TestAddedLines(t *testing.T) {
	a := []string{"a", "b", "}", "c", "}", "d"}
	b := []string{"a", "b", "}", "x", "}", "c", "}", "d"}
	got := addedLines(a, b)
	if !got[4] || got[1] || got[2] || got[6] || got[8] || len(got) != 2 {
		t.Errorf("added = %v", got)
	}
	if got := addedLines(nil, []string{"x", "y"}); len(got) != 2 {
		t.Errorf("new file: %v", got)
	}
}

const funcBefore = `static void upperFunc(sqlite3_context *c, int n, sqlite3_value **v){
  helper(c);
}
static void instrFunc(sqlite3_context *c, int n, sqlite3_value **v){
  int x = 1;
}
static int helper(sqlite3_context *c){
  return 0;
}
void sqlite3RegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(upper,  1, 0, 0, upperFunc ),
    FUNCTION(instr,  2, 0, 0, instrFunc ),
  };
}
`

func TestChangedKeywords(t *testing.T) {
	after := strings.Replace(funcBefore, "int x = 1;", "int x = 2;", 1)
	if got := changedKeywords([]byte(funcBefore), []byte(after)); !reflect.DeepEqual(got, []string{"instr"}) {
		t.Errorf("modified instrFunc: %v", got)
	}
	after = strings.Replace(funcBefore, "    FUNCTION(instr,", "    FUNCTION(kcook_x, 1, 0, 0, upperFunc ),\n    FUNCTION(instr,", 1)
	if got := changedKeywords([]byte(funcBefore), []byte(after)); !reflect.DeepEqual(got, []string{"kcook_x"}) {
		t.Errorf("new row: %v", got)
	}
	after = strings.Replace(funcBefore, "return 0;", "return 1;", 1)
	if got := changedKeywords([]byte(funcBefore), []byte(after)); !reflect.DeepEqual(got, []string{"helper"}) {
		t.Errorf("helper: %v", got)
	}
}

func TestSelectTests(t *testing.T) {
	base, src := t.TempDir(), t.TempDir()
	write := func(root, rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(base, "src/func.c", funcBefore)
	write(src, "src/func.c", strings.Replace(funcBefore, "int x = 1;", "int x = 2;", 1))
	for _, root := range []string{base, src} {
		write(root, "test/instr.test", "do_execsql_test 1 {SELECT instr('a','b')}\ndo_execsql_test 2 {SELECT INSTR('a','b')}\n")
		write(root, "test/misc.test", "do_execsql_test 1 {SELECT instr ('a','b')}\n")
		write(root, "test/mallocX.test", "do_execsql_test 1 {SELECT instr('a','b')}\n")
		write(root, "test/func.test", "do_execsql_test 1 {SELECT upper('a')}\n")
		write(root, "test/func10.test", "")
		write(root, "test/func2.test", "")
		write(root, "test/other.test", "")
	}
	sel := Adapter{}.SelectTests(engine.Workspace{Src: src}, base, []string{"src/func.c"}, 4)
	want := []string{"test/instr.test", "test/misc.test", "test/func.test", "test/func2.test"}
	if !reflect.DeepEqual(sel.Files, want) || !reflect.DeepEqual(sel.Keywords, []string{"instr"}) {
		t.Errorf("selection = %v (keywords %v), want %v", sel.Files, sel.Keywords, want)
	}
	if sel.Rule == "" {
		t.Error("selection needs a rule")
	}
}

func TestHarnessSteps(t *testing.T) {
	src, build := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "src", "sqlite.h.in"), "")
	ws := engine.Workspace{Src: src, Build: build}
	if cmds, why := (Adapter{}).HarnessSteps(ws); cmds != nil || !strings.Contains(why, "not configured") {
		t.Errorf("unconfigured: %v %q", cmds, why)
	}
	writeFile(t, filepath.Join(build, "Makefile"), "HAVE_TCL = 0\n")
	if cmds, why := (Adapter{}).HarnessSteps(ws); cmds != nil || !strings.Contains(why, "without Tcl") {
		t.Errorf("no tcl: %v %q", cmds, why)
	}
	writeFile(t, filepath.Join(build, "Makefile"), "HAVE_TCL = 1\n")
	cmds, _ := (Adapter{}).HarnessSteps(ws)
	if len(cmds) != 1 || cmds[0].Argv[len(cmds[0].Argv)-1] != "testfixture" || cmds[0].Dir != build {
		t.Errorf("steps = %+v", cmds)
	}
	cmd, progress := (Adapter{}).TestCommand(ws, "/tmp/d", "/x/func.test")
	if cmd.Argv[0] != filepath.Join(build, "testfixture") || cmd.Dir != "/tmp/d" || filepath.Dir(progress) != "/tmp/d" ||
		cmd.Timeout == 0 || !strings.HasPrefix(cmd.Env[0], TestDirEnv+"=") {
		t.Errorf("test command = %+v, progress %q", cmd, progress)
	}
}

func TestSelectTestsSQLite(t *testing.T) {
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout")
	}
	before, err := os.ReadFile(filepath.Join(src, "src", "func.c"))
	if err != nil {
		t.Fatal(err)
	}
	ov := t.TempDir()
	if err := os.Symlink(filepath.Join(src, "test"), filepath.Join(ov, "test")); err != nil {
		t.Fatal(err)
	}

	edit := func(old, new string) engine.TestSelection {
		after := strings.Replace(string(before), old, new, 1)
		if after == string(before) {
			t.Fatalf("edit %q did not apply", old)
		}
		writeFile(t, filepath.Join(ov, "src", "func.c"), after)
		return Adapter{}.SelectTests(engine.Workspace{Src: ov}, src, []string{"src/func.c"}, 6)
	}
	sel := edit("static void instrFunc(", "static void instrFunc(\n")
	t.Logf("instrFunc edit: keywords %v → %v", sel.Keywords, sel.Files)
	if len(sel.Keywords) != 1 || sel.Keywords[0] != "instr" || len(sel.Files) == 0 || sel.Files[0] != "test/instr.test" {
		t.Errorf("instrFunc edit selected %v (keywords %v)", sel.Files, sel.Keywords)
	}
	sel = edit("    FUNCTION(instr,              2, 0, 0, instrFunc        ),\n",
		"    FUNCTION(instr,              2, 0, 0, instrFunc        ),\n    FUNCTION(kcook_charat,       2, 0, 0, instrFunc  ),\n")
	t.Logf("new function: keywords %v → %v", sel.Keywords, sel.Files)
	if len(sel.Files) != 6 || sel.Files[0] != "test/func.test" {
		t.Errorf("new function selected %v", sel.Files)
	}
}
