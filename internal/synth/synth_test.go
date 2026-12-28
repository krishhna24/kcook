package synth

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/repo"
)

const miniFunc = `#include "mini.h"

/*
** lengthFunc doc.
*/
static void lengthFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  /* a { brace in a comment and "}" in a string */
  sqlite3_result_int(context, sqlite3_value_bytes(argv[0]));
}

static void
upperFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  sqlite3_result_null(context);
}

void registerFuncs(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(length,  1, 0, 0, lengthFunc ),
    FUNCTION(upper,   1, 0, 0, upperFunc  ),
  };
  install(aBuiltinFunc);
}
`

func unitFor() Unit {
	return Unit{
		ID: "u1", File: "src/func.c", Callback: "twiceFunc", SQLName: "twice",
		Signature:    "static void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv)",
		Registration: "FUNCTION(twice, 1, 0, 0, twiceFunc ),", Anchor: "lengthFunc", Table: "aBuiltinFunc",
	}
}

const goodReply = "Here you go.\n```c helper\nstatic int twiceOf(int x){ return 2*x; }\n```\n" +
	"```c callback\nstatic void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){\n" +
	"  sqlite3_result_int(context, twiceOf(sqlite3_value_int(argv[0])));\n}\n```\n" +
	"```c registration\nFUNCTION(twice, 1, 0, 0, twiceFunc )\n```\n"

func TestParseCode(t *testing.T) {
	c, err := ParseCode(goodReply, unitFor())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Helpers) != 1 || !strings.Contains(c.Callback, "twiceFunc(") || c.Registration != "FUNCTION(twice, 1, 0, 0, twiceFunc )," {
		t.Fatalf("parsed %+v", c)
	}
	bad := []struct{ name, reply string }{
		{"no callback", "```c registration\nFUNCTION(twice,1,0,0,twiceFunc),\n```"},
		{"wrong name", "```c callback\nstatic void otherFunc(void){}\n```\n```c registration\nFUNCTION(twice,1,0,0,twiceFunc),\n```"},
		{"no registration", "```c callback\nstatic void twiceFunc(void){}\n```"},
		{"unbalanced", "```c callback\nstatic void twiceFunc(void){\n```\n```c registration\nFUNCTION(twice,1,0,0,twiceFunc),\n```"},
	}
	for _, b := range bad {
		var fe *FormatError
		if _, err := ParseCode(b.reply, unitFor()); !errors.As(err, &fe) {
			t.Errorf("%s: err = %v, want *FormatError", b.name, err)
		}
	}
}

func TestModePolicy(t *testing.T) {
	p := ModePolicy{K: 2}
	for n, want := range []Mode{ModeTemplate, ModeTemplate, ModeFree, ModeFree} {
		if got, _ := p.Mode("u", n, true); got != want {
			t.Errorf("n=%d: %s, want %s", n, got, want)
		}
	}
	if got, _ := p.Mode("u", 0, false); got != ModeFree {
		t.Errorf("no template: %s", got)
	}
	q := ModePolicy{K: 10, Alpha: 0.5, Seed: 42}
	var a, b []Mode
	for n := range 10 {
		m1, _ := q.Mode("unit-a", n, true)
		m2, _ := q.Mode("unit-a", n, true)
		a, b = append(a, m1), append(b, m2)
	}
	if strings.Join(modes(a), ",") != strings.Join(modes(b), ",") {
		t.Fatal("same seed gave different modes")
	}
	if a[0] != ModeTemplate {
		t.Error("attempt 0 must always be template mode")
	}
	free := 0
	for _, m := range a {
		if m == ModeFree {
			free++
		}
	}
	if free == 0 {
		t.Error("alpha=0.5 never chose free mode in 10 draws")
	}
}

func modes(ms []Mode) []string {
	var s []string
	for _, m := range ms {
		s = append(s, string(m))
	}
	return s
}

func TestParseRow(t *testing.T) {
	m, args, ok := ParseRow("  WAGGREGATE(sum, 1,0,0, sumStep, sumFinalize, sumFinalize, sumInverse, 0),")
	if !ok || m != "WAGGREGATE" || len(args) != 9 || args[0] != "sum" || args[4] != "sumStep" {
		t.Fatalf("%q %q %v", m, args, ok)
	}
	if _, args, _ := ParseRow("FUNCTION2(unlikely, 1, 0, 0, noopFunc, SQLITE_FUNC_UNLIKELY|f(x,y))"); len(args) != 6 {
		t.Fatalf("nested parens: %q", args)
	}
}

func TestFindFuncAndTable(t *testing.T) {
	src := []byte(miniFunc)
	s, e, ok := findFunc(src, "lengthFunc")
	if !ok || s != 5 || e != 12 {
		t.Fatalf("lengthFunc lines %d-%d %v", s, e, ok)
	}
	s, e, ok = findFunc(src, "upperFunc")
	if !ok || s != 14 || e != 17 {
		t.Fatalf("upperFunc (return type on its own line) %d-%d %v", s, e, ok)
	}
	if _, _, ok := findFunc(src, "install"); ok {
		t.Fatal("a call is not a definition")
	}
	s, e, ok = findTable(src, "aBuiltinFunc")
	if !ok || s != 20 || e != 23 {
		t.Fatalf("table %d-%d %v", s, e, ok)
	}
}

func gitRepo(t *testing.T) repo.Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "func.c"), []byte(miniFunc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	return repo.Workspace{Root: dir}
}

func TestApplyAndRevert(t *testing.T) {
	ws := gitRepo(t)
	code, err := ParseCode(goodReply, unitFor())
	if err != nil {
		t.Fatal(err)
	}
	anchor := &Sibling{SQLName: "length", Callback: "lengthFunc", Registration: "FUNCTION(length,  1, 0, 0, lengthFunc ),"}
	ctx := context.Background()
	p, err := Apply(ctx, ws, []Piece{{Unit: unitFor(), Anchor: anchor, Code: code}})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(ws.Root, "src", "func.c"))
	lines := strings.Split(string(got), "\n")
	idx := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}
	if at := idx("twiceOf(int x)"); at <= idx("sqlite3_value_bytes") || at >= idx("upperFunc(") {
		t.Errorf("callback misplaced:\n%s", got)
	}
	if r := idx("FUNCTION(twice"); r != idx("FUNCTION(length")+1 || !strings.HasPrefix(lines[r], "    FUNCTION(twice") {
		t.Errorf("registration misplaced:\n%s", got)
	}
	for _, s := range p.Spans {
		if s.What == "registration" && !strings.Contains(lines[s.Start-1], "FUNCTION(twice") {
			t.Errorf("registration span %+v -> %q", s, lines[s.Start-1])
		}
		if s.What == "callback" && !strings.Contains(strings.Join(lines[s.Start-1:s.End], "\n"), "twiceFunc(") {
			t.Errorf("callback span %+v wrong", s)
		}
	}
	if u, ok := p.UnitFor("src/func.c", p.Spans[0].Start+2); !ok || u != "u1" {
		t.Errorf("UnitFor = %q %v", u, ok)
	}
	if err := repo.Apply(ctx, ws, []byte(p.Diff)); err == nil {
		t.Log("re-apply accepted (insertion found a new position)")
		rev, _ := ReverseDiff(p.Diff)
		if err := repo.Apply(ctx, ws, []byte(rev)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Revert(ctx, ws, p); err != nil {
		t.Fatalf("revert: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(ws.Root, "src", "func.c"))
	if string(after) != miniFunc {
		t.Fatalf("revert did not restore the file:\n%s", after)
	}
}

func TestApplyFallbackAnchors(t *testing.T) {
	ws := gitRepo(t)
	u := unitFor()
	u.Anchor = "missingFunc"
	code, _ := ParseCode(goodReply, u)
	p, err := Apply(context.Background(), ws, []Piece{{Unit: u, Code: code}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(ws.Root, "src", "func.c"))
	s := string(got)
	if at := strings.Index(s, "twiceOf"); at <= strings.Index(s, "upperFunc(") || at >= strings.Index(s, "registerFuncs") {
		t.Errorf("callback misplaced:\n%s", s)
	}
	if strings.Index(s, "FUNCTION(twice") <= strings.Index(s, "FUNCTION(upper") {
		t.Errorf("row misplaced:\n%s", s)
	}
	for h := range strings.SplitSeq(p.Diff, "\n") {
		if strings.HasPrefix(h, "@@") {
			if !hunkRE.MatchString(h) {
				t.Errorf("bad header %q", h)
			}
		}
	}
	u.Table = "noSuchTable"
	if _, err := Build(ws.Root, []Piece{{Unit: u, Code: code}}); !errors.Is(err, ErrNoAnchor) {
		t.Errorf("no table: err = %v", err)
	}
}

func brief() *Brief {
	return &Brief{
		Spec: Spec{
			Name: "twice", Category: "scalar", Signature: "twice(x integer) -> integer",
			Description: "Twice x.", Examples: []Example{{SQL: "SELECT twice(2);", Expected: "4"}, {SQL: "SELECT twice(NULL);", Null: true}},
		},
		Siblings: []Sibling{{
			SQLName: "length", Callback: "lengthFunc", File: "src/func.c",
			Registration: "FUNCTION(length, 1, 0, 0, lengthFunc ),", Source: "static void lengthFunc(...){...}",
		}},
		Templates: []Template{{Lines: []string{"{", "ID = sqlite3_value_type(argv[0]);", Hole, "}"}, Support: []string{"lengthFunc", "upperFunc"}}},
		Decls:     []Decl{{Name: "sqlite3_result_int", Kind: "proto", Text: "void sqlite3_result_int(sqlite3_context*, int);"}},
	}
}

func TestGenerateModesAndPrompt(t *testing.T) {
	fake := llm.NewFake(llm.Reply(goodReply, llm.Usage{InputTokens: 10, OutputTokens: 10}),
		llm.Reply(goodReply, llm.Usage{InputTokens: 10, OutputTokens: 10}),
		llm.Reply("I refuse to use blocks.", llm.Usage{}))
	s := &Synthesizer{Client: fake, Model: "m", Temperature: new(0.0), Policy: ModePolicy{K: 1}}
	ctx := context.Background()

	r, err := s.Generate(ctx, Request{Brief: brief(), Unit: unitFor()})
	if err != nil || r.Mode != ModeTemplate || r.Template == nil {
		t.Fatalf("attempt 0: mode %s err %v", r.Mode, err)
	}
	r, err = s.Generate(ctx, Request{
		Brief: brief(), Unit: unitFor(), Failures: 1,
		Previous: &r.Code, Feedback: &Feedback{
			Failures: []FailureLine{{Stage: "sql", Kind: "wrong_result", Message: "got 5 want 4"}},
			Rows:     []Row{{Input: "SELECT twice(2);", Expected: "4", Got: "5"}},
		},
	})
	if err != nil || r.Mode != ModeFree {
		t.Fatalf("attempt 1: mode %s err %v", r.Mode, err)
	}
	reqs := fake.Requests()
	first, second := reqs[0].Messages[0].Content, reqs[1].Messages[0].Content
	for _, want := range []string{PromptVersion, "## Mode: template", "<HOLE>", "lengthFunc, upperFunc", "`SELECT twice(NULL);` → NULL", "sqlite3_result_int(sqlite3_context*, int);"} {
		if !strings.Contains(first, want) {
			t.Errorf("template prompt lacks %q:\n%s", want, first)
		}
	}
	for _, want := range []string{"## Mode: free", "closest sibling, lengthFunc", "| `SELECT twice(2);` | 4 | 5 |", "## Your previous code"} {
		if !strings.Contains(second, want) {
			t.Errorf("repair prompt lacks %q:\n%s", want, second)
		}
	}
	if strings.Contains(second, "<HOLE>") {
		t.Error("free-mode prompt still shows the skeleton")
	}
	if !strings.Contains(reqs[0].System, "```c callback") {
		t.Error("system prompt does not teach the block format")
	}
	var fe *FormatError
	if _, err := s.Generate(ctx, Request{Brief: brief(), Unit: unitFor()}); !errors.As(err, &fe) {
		t.Fatalf("prose reply: err = %v", err)
	}
}

func TestReverseDiffHeaders(t *testing.T) {
	d := "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -3,6 +3,8 @@ ctx\n a\n+b\n+c\n d\n"
	r, err := ReverseDiff(d)
	if err != nil {
		t.Fatal(err)
	}
	want := "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -3,8 +3,6 @@ ctx\n a\n-b\n-c\n d\n"
	if r != want {
		t.Fatalf("got\n%s\nwant\n%s", r, want)
	}
	if a, rm := DiffStats(d); a != 2 || rm != 0 {
		t.Errorf("stats %d %d", a, rm)
	}
}
