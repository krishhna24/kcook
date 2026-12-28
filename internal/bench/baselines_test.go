package bench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/llm"
)

const miniFuncC = `#include "sqliteInt.h"

/*
** Implementation of the twice() function.
*/
static void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  sqlite3_result_int64(context, 2*sqlite3_value_int64(argv[0]));
}

static void onceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  sqlite3_result_value(context, argv[0]);
}

void sqlite3RegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(once,               1, 0, 0, onceFunc         ),
    FUNCTION(twice,              1, 0, 0, twiceFunc        ),
  };
  sqlite3InsertBuiltinFuncs(aBuiltinFunc, ArraySize(aBuiltinFunc));
}
`

func miniTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "func.c"), []byte(miniFuncC), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

var twiceTask = Task{
	ID: "masked-twice", Kind: KindMasked, SQLName: "twice", Category: "math", Difficulty: Easy,
	Mask:  &MaskSpec{File: "src/func.c", Callbacks: []string{"twiceFunc"}, Registrations: []string{"twice"}},
	Tests: []TestCase{{SQL: "SELECT twice(21)", Expect: []string{"42"}}},
}

const twicePatch = `--- a/src/func.c
+++ b/src/func.c
@@ -2,2 +2,6 @@

+static void twiceFunc(sqlite3_context *c, int n, sqlite3_value **v){
+  sqlite3_result_int64(c, 2*sqlite3_value_int64(v[0]));
+}
+
 static void onceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
`

func TestMaskedTreeTaskFile(t *testing.T) {
	root := miniTree(t)
	f, err := MaskedTree{Root: root}.TaskFile(context.Background(), twiceTask)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(f.Content), "twiceFunc") {
		t.Fatal("masked file still has the callback")
	}
	lines := strings.Split(string(f.Content), "\n")
	if f.HoleLine < 1 || !strings.Contains(strings.Join(lines[f.HoleLine-1:f.HoleLine+2], "\n"), "onceFunc") {
		t.Errorf("hole line %d is not next to onceFunc:\n%s", f.HoleLine, f.Content)
	}
	if f.RegLine < 1 || !strings.Contains(lines[f.RegLine-2]+lines[f.RegLine-1], "once") {
		t.Errorf("registration line %d is not at the table row", f.RegLine)
	}
	ex := f.Excerpt(Window{Before: 2, After: 1})
	if !strings.Contains(ex, "|") || strings.Contains(ex, "twice") {
		t.Errorf("excerpt:\n%s", ex)
	}

	sealed := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sealed, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sealed, "src", "func.c"), f.Content, 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := MaskedTree{Root: sealed, Masked: true, Pristine: root}.TaskFile(context.Background(), twiceTask)
	if err != nil {
		t.Fatal(err)
	}
	if string(g.Content) != string(f.Content) || g.HoleLine != f.HoleLine || g.RegLine != f.RegLine {
		t.Errorf("sealed view differs: hole %d/%d reg %d/%d", g.HoleLine, f.HoleLine, g.RegLine, f.RegLine)
	}

	m, err := MaskedTree{Root: root}.TaskFile(context.Background(), Task{ID: "missing-x", Kind: KindMissing, SQLName: "x", Category: "math"})
	if err != nil {
		t.Fatal(err)
	}
	if m.HoleLine != 0 || m.RegLine != 15 {
		t.Errorf("missing task: hole %d, reg %d", m.HoleLine, m.RegLine)
	}
}

func TestSpecHidesOracle(t *testing.T) {
	s := Spec(twiceTask)
	if !strings.Contains(s, "twice") || strings.Contains(s, "twiceFunc") || strings.Contains(s, "SELECT") || strings.Contains(s, "42") {
		t.Errorf("spec leaks or lacks: %s", s)
	}
	ms := Spec(Task{ID: "missing-x", Kind: KindMissing, SQLName: "x", Source: "DuckDB", Semantics: "returns 1", Registration: []string{"FUNCTION(x, 0, 0, 0, xFunc)"}})
	if !strings.Contains(ms, "returns 1") || !strings.Contains(ms, "DuckDB") || !strings.Contains(ms, "FUNCTION(x") {
		t.Errorf("missing spec: %s", ms)
	}
}

func TestDirectBaseline(t *testing.T) {
	root := miniTree(t)
	fake := llm.NewFake(llm.Reply("Here it is:\n```diff\n"+twicePatch+"```\n", llm.Usage{InputTokens: 1000, OutputTokens: 200}))
	a := NewDirect(fake, llm.PlaceholderModel, MaskedTree{Root: root})
	a.Prices = llm.PlaceholderPrices()
	if a.Name() != "direct" {
		t.Errorf("name %s", a.Name())
	}
	at, err := a.Run(context.Background(), twiceTask)
	if err != nil {
		t.Fatal(err)
	}
	if at.Patch != twicePatch || at.Err != "" {
		t.Errorf("patch %q err %q", at.Patch, at.Err)
	}
	if at.Tokens.Input != 1000 || at.Tokens.Output != 200 || at.CostUSD <= 0 || at.WallTime <= 0 {
		t.Errorf("accounting %+v", at)
	}
	req := fake.Requests()[0]
	msg := req.Messages[0].Content
	if req.MaxTokens <= 0 || req.Model != llm.PlaceholderModel || !strings.Contains(req.System, "```diff") {
		t.Errorf("request %+v", req)
	}
	if !strings.Contains(msg, "onceFunc") || strings.Contains(msg, "twiceFunc") || strings.Contains(msg, "SELECT twice") || strings.Contains(msg, "characterization") {
		t.Errorf("prompt:\n%s", msg)
	}
}

func TestContextBaseline(t *testing.T) {
	root := miniTree(t)
	fake := llm.NewFake(llm.Reply("no diff here", llm.Usage{InputTokens: 10}))
	var gotFile string
	ch := CharacterizerFunc(func(ctx context.Context, tk Task, f TaskFile) (string, error) {
		gotFile = f.Path
		return "related: once (same_macro)\n" + strings.Repeat("x", 100), nil
	})
	a := NewContext(fake, "m", MaskedTree{Root: root}, ch)
	a.MaxContextChars = 50
	if a.Name() != "context" {
		t.Errorf("name %s", a.Name())
	}
	at, err := a.Run(context.Background(), twiceTask)
	if err != nil {
		t.Fatal(err)
	}
	if at.Patch != "" || at.Err == "" {
		t.Errorf("no-diff reply: patch %q err %q", at.Patch, at.Err)
	}
	if at.CostUSD != 0 {
		t.Error("cost without a price table")
	}
	msg := fake.Requests()[0].Messages[0].Content
	if gotFile != "src/func.c" || !strings.Contains(msg, "related: once") || !strings.Contains(msg, "[characterization truncated]") {
		t.Errorf("prompt:\n%s", msg)
	}

	bad := NewContext(llm.NewFake(), "m", MaskedTree{Root: root}, CharacterizerFunc(func(context.Context, Task, TaskFile) (string, error) {
		return "", errors.New("index not built")
	}))
	if _, err := bad.Run(context.Background(), twiceTask); err == nil || !strings.Contains(err.Error(), "index not built") {
		t.Errorf("characterizer error: %v", err)
	}
	if _, err := NewDirect(llm.NewFake(), "m", MaskedTree{Root: root}).Run(context.Background(), twiceTask); !errors.Is(err, llm.ErrFakeExhausted) {
		t.Errorf("llm error: %v", err)
	}
}

func TestExtractPatch(t *testing.T) {
	cases := map[string]string{
		"```diff\n" + twicePatch + "```":                                      twicePatch,
		"```patch\r\n" + strings.ReplaceAll(twicePatch, "\n", "\r\n") + "```": twicePatch,
		"Sure.\n" + twicePatch:                                                twicePatch,
		strings.TrimSuffix(twicePatch, "\n"):                                  twicePatch,
		"no diff":                                                             "",
		"```diff\n--- a/x\n```":                                               "",
	}
	for in, want := range cases {
		if got := ExtractPatch(in); got != want {
			t.Errorf("ExtractPatch(%q) = %q, want %q", in, got, want)
		}
	}
}
