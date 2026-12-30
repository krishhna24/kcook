package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/agent"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/validate"
)

const runMiniHeader = `typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;
typedef struct FuncDef { const char *zName; int nArg; void (*xFunc)(sqlite3_context*, int, sqlite3_value**); } FuncDef;
#define FUNCTION(zName, nArg, iArg, bNC, xFunc) { #zName, nArg, xFunc }
#define SQLITE_NULL 5
int sqlite3_value_type(sqlite3_value*);
int sqlite3_value_int(sqlite3_value*);
void sqlite3_result_int(sqlite3_context*, int);
void sqlite3_result_null(sqlite3_context*);
`

const runMiniFunc = `#include "mini.h"

static void absFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  int x;
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }
  x = sqlite3_value_int(argv[0]);
  sqlite3_result_int(context, x<0 ? -x : x);
}

void registerFuncs(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(abs,     1, 0, 0, absFunc    ),
  };
  (void)aBuiltinFunc;
}
`

const runMiniTask = `name: twice
engine: sqlite
category: scalar
signature:
  args:
    - {name: x, type: integer}
  returns: integer
description: Return 2*x, or NULL for NULL.
examples:
  - sql: "SELECT twice(2);"
    expected: "4"
hints:
  macro: FUNCTION
  table: aBuiltinFunc
`

const runGoodReply = "```c callback\nstatic void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){\n" +
	"  (void)argc;\n  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }\n" +
	"  sqlite3_result_int(context, 2*sqlite3_value_int(argv[0]));\n}\n```\n" +
	"```c registration\nFUNCTION(twice, 1, 0, 0, twiceFunc ),\n```\n"

func runFixture(t *testing.T) (repoDir, taskPath string) {
	t.Helper()
	dir := t.TempDir()
	repoDir = filepath.Join(dir, "engine")
	if err := os.MkdirAll(filepath.Join(repoDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"src/mini.h": runMiniHeader, "src/func.c": runMiniFunc} {
		if err := os.WriteFile(filepath.Join(repoDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := agent.InitSnapshotRepo(context.Background(), repoDir); err != nil {
		t.Fatal(err)
	}
	taskPath = filepath.Join(dir, "twice.yaml")
	if err := os.WriteFile(taskPath, []byte(runMiniTask), 0o644); err != nil {
		t.Fatal(err)
	}
	return repoDir, taskPath
}

func withRunFake(t *testing.T, c llm.Client) { t.Helper(); withFakeProvider(t, c) }

func runArgs(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := rootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"run"}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String() + errb.String(), err
}

func TestRunRefusesUnsafeOrBadFlags(t *testing.T) {
	_, task := runFixture(t)
	for name, args := range map[string][]string{
		"anthropic without budget": {"--provider", "anthropic"},
		"replay and record":        {"--replay", "a", "--record", "b"},
		"unknown provider":         {"--provider", "other"},
		"bad level":                {"--validate-level", "L9"},
		"zero budget":              {"--budget-usd", "0"},
		"script with anthropic":    {"--provider", "anthropic", "--budget-usd", "1", "--script", "x.yaml"},
		"missing script":           {"--script", "/nonexistent/script.yaml"},
		"bad ranker":               {"--ranker", "best"},
		"bad planner":              {"--planner", "magic"},
		"replay dir missing":       {"--replay", "/nonexistent/cassettes"},
	} {
		_, err := runArgs(t, append([]string{"--task", task, "--db", filepath.Join(t.TempDir(), "k.db")}, args...)...)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if name == "anthropic without budget" && !strings.Contains(err.Error(), "--budget-usd") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := runArgs(t); err == nil || !strings.Contains(err.Error(), "--task") {
		t.Errorf("missing --task: %v", err)
	}
}

func TestRunRecordThenReplay(t *testing.T) {
	if ok, why := validate.CheckEnv(context.Background()).CanRun(validate.StageSyntax); !ok {
		t.Skip(why)
	}
	repoDir, task := runFixture(t)
	work := t.TempDir()
	cassettes := filepath.Join(work, "cassettes")
	common := []string{
		"--task", task, "--repo", repoDir, "--validate-level", "L1", "--planner", "single",
		"--db", filepath.Join(work, "db", "kcook.db"), "--work", filepath.Join(work, "sessions"),
	}

	withRunFake(t, llm.NewFake(llm.Reply(runGoodReply, llm.Usage{InputTokens: 1000, OutputTokens: 200})))
	out, err := runArgs(t, append(common, "--record", cassettes)...)
	if err != nil {
		t.Fatalf("record run: %v\n%s", err, out)
	}
	for _, want := range []string{": succeeded (passed)", "+    FUNCTION(twice, 1, 0, 0, twiceFunc ),", "spent $0.0200"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if reports, _ := filepath.Glob(filepath.Join(work, "db", "reports", "*", "report.md")); len(reports) != 1 {
		t.Errorf("reports: %v", reports)
	}
	if left, _ := os.ReadDir(filepath.Join(work, "sessions")); len(left) != 0 {
		t.Errorf("session work dir not cleaned: %v", left)
	}

	withRunFake(t, llm.ClientFunc(func(context.Context, llm.Request) (llm.Response, error) {
		return llm.Response{}, errors.New("replay must not call the provider")
	}))
	out, err = runArgs(t, append(common, "--replay", cassettes)...)
	if err != nil || !strings.Contains(out, ": succeeded (passed)") {
		t.Fatalf("replay run: %v\n%s", err, out)
	}
}

func TestRunScriptedWithApprovedPlan(t *testing.T) {
	if ok, why := validate.CheckEnv(context.Background()).CanRun(validate.StageSyntax); !ok {
		t.Skip(why)
	}
	repoDir, task := runFixture(t)
	work := t.TempDir()
	approved := `{"task":"twice","plan":{"strategy":"reuse-sibling","summary":"double x next to abs",
"units":[{"file":"src/func.c","symbol":"twiceFunc","kind":"new",
"signature":"static void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv)",
"description":"2*x","steps":["NULL in, NULL out","2*x"],"referenced_symbols":["sqlite3_value_int"],"guards":[],
"registration":{"table":"aBuiltinFunc","line":"FUNCTION(twice, 1, 0, 0, twiceFunc ),"}}]},"score":{"r":1}}`
	planPath := filepath.Join(work, "approved.json")
	writeFile(t, planPath, []byte(approved))
	bad := strings.Replace(runGoodReply, "sqlite3_value_int(", "sqlite3_value_itn(", 1)
	indent := func(s string) string {
		return "      " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n      ")
	}
	script := "title: test\nnotice: scripted for a test\nreplies:\n  - label: typo\n    content: |\n" + indent(bad) +
		"\n  - label: fixed\n    content: |\n" + indent(runGoodReply) + "\n"
	scriptPath := filepath.Join(work, "script.yaml")
	writeFile(t, scriptPath, []byte(script))

	out, err := runArgs(t, "--task", task, "--repo", repoDir, "--validate-level", "L1", "--plan", planPath, "--script", scriptPath,
		"--db", filepath.Join(work, "db", "kcook.db"), "--work", filepath.Join(work, "sessions"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"SCRIPTED RUN", "NOT generated by a model", "approved plan", "1 repair round(s)", ": succeeded (passed)",
		"report.html", "was scripted from",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if _, err := runArgs(t, "--task", task, "--repo", repoDir, "--plan", filepath.Join(work, "nope.json"), "--db", filepath.Join(work, "k.db")); err == nil {
		t.Error("missing --plan accepted")
	}
}
