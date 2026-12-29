package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/memory"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

const miniHeader = `typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;
typedef struct FuncDef {
  const char *zName;
  int nArg;
  void (*xFunc)(sqlite3_context*, int, sqlite3_value**);
} FuncDef;
#define FUNCTION(zName, nArg, iArg, bNC, xFunc) { #zName, nArg, xFunc }
#define SQLITE_NULL 5
int sqlite3_value_type(sqlite3_value*);
int sqlite3_value_int(sqlite3_value*);
void sqlite3_result_int(sqlite3_context*, int);
void sqlite3_result_null(sqlite3_context*);
void install(FuncDef*, int);
`

const miniFunc = `#include "mini.h"

/* length(X): a stand-in. */
static void lengthFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  sqlite3_result_int(context, sqlite3_value_int(argv[0]));
}

/* abs(X) */
static void absFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  int x;
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }
  x = sqlite3_value_int(argv[0]);
  sqlite3_result_int(context, x<0 ? -x : x);
}

void registerFuncs(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(length,  1, 0, 0, lengthFunc ),
    FUNCTION(abs,     1, 0, 0, absFunc    ),
  };
  install(aBuiltinFunc, 2);
}
`

func miniRepo(t *testing.T) repo.Repo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tree")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"src/mini.h": miniHeader, "src/func.c": miniFunc} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if err := InitSnapshotRepo(ctx, dir); err != nil {
		t.Fatal(err)
	}
	r, err := repo.Register(ctx, dir, "sqlite", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func twiceSpec() synth.Spec {
	return synth.Spec{
		Name: "twice", Category: "scalar", Signature: "twice(x integer) -> integer", NArgs: []int{1},
		ArgTypes: []string{"integer"}, Returns: "integer", Description: "Return 2*x, or NULL for NULL.",
		Examples: []synth.Example{{SQL: "SELECT twice(2);", Expected: "4"}, {SQL: "SELECT twice(NULL);", Null: true}},
		Macro:    "FUNCTION", Table: "aBuiltinFunc",
	}
}

func miniBrief() *synth.Brief {
	return &synth.Brief{
		Siblings: []synth.Sibling{
			{SQLName: "abs", Callback: "absFunc", File: "src/func.c", Macro: "FUNCTION", Table: "aBuiltinFunc", Registration: "FUNCTION(abs,     1, 0, 0, absFunc    ),", Score: 4},
			{SQLName: "length", Callback: "lengthFunc", File: "src/func.c", Macro: "FUNCTION", Table: "aBuiltinFunc", Registration: "FUNCTION(length,  1, 0, 0, lengthFunc ),", Score: 4},
		},
		Templates: []synth.Template{{Lines: []string{"{", "if( sqlite3_value_type(argv[0])==SQLITE_NULL ) " + synth.Hole, synth.Hole, "}"}, Support: []string{"absFunc", "lengthFunc"}}},
		Decls: []synth.Decl{
			{Name: "sqlite3_value_int", Kind: "proto", File: "src/mini.h", Text: "int sqlite3_value_int(sqlite3_value*);"},
			{Name: "sqlite3_result_int", Kind: "proto", File: "src/mini.h", Text: "void sqlite3_result_int(sqlite3_context*, int);"},
		},
		TargetFile: "src/func.c",
	}
}

func reply(body string) llm.FakeStep { return replyFor("twice", body) }

func replyFor(name, body string) llm.FakeStep {
	return llm.Reply("```c callback\nstatic void "+name+"Func(sqlite3_context *context, int argc, sqlite3_value **argv){\n"+
		"  (void)argc;\n"+body+"\n}\n```\n```c registration\nFUNCTION("+name+", 1, 0, 0, "+name+"Func ),\n```\n",
		llm.Usage{InputTokens: 1200, OutputTokens: 300})
}

const goodBody = `  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }
  sqlite3_result_int(context, 2*sqlite3_value_int(argv[0]));`

const typoBody = `  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }
  sqlite3_result_int(context, 2*sqlite3_value_itn(argv[0]));`

type harness struct {
	t      *testing.T
	store  *store.Store
	fake   *llm.Fake
	budget *llm.Budget
	cfg    Config
	log    *bytes.Buffer
}

func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(dir, "kcook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	return st
}

func newHarness(t *testing.T, capUSD float64, validator Validator, steps ...llm.FakeStep) *harness {
	t.Helper()
	ctx := context.Background()
	r := miniRepo(t)
	work := t.TempDir()
	st := openStore(t, work)
	fake := llm.NewFake(steps...)
	budget, err := llm.NewBudget(fake, llm.BudgetOptions{CapUSD: capUSD, Prices: llm.PlaceholderPrices()})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.NewManager(filepath.Join(work, "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	maxLevel := validate.L3
	if validator == nil {
		env := validate.CheckEnv(ctx)
		if ok, why := env.CanRun(validate.StageSyntax); !ok {
			t.Skip(why)
		}
		validator = PipelineValidator{Pipeline: &validate.Pipeline{Engine: sqliteAdapter, Env: &env, MaxLevel: validate.L1}}
		maxLevel = validate.L1
	}
	ix, err := index.Build(ctx, r.Root, index.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, store: st, fake: fake, budget: budget, log: &bytes.Buffer{}}
	h.cfg = Config{
		Store: st, LLM: budget, Budget: budget, Prices: llm.PlaceholderPrices(), PriceTableDate: "placeholder",
		Model: llm.PlaceholderModel, MaxTokens: 2048, Temperature: new(0.0), Policy: synth.ModePolicy{K: 2, Seed: 1},
		Characterizer: StaticCharacterizer{Brief: miniBrief()}, Planner: SingleUnitPlanner{}, Validator: validator,
		Decls:  &IndexDeclarations{Index: ix, Source: characterize.NewDirSource(r.Root), PreferFile: "src/func.c"},
		Memory: memory.New(st, memory.DefaultGate), Shape: SQLiteShape,
		Repo: r, Worktrees: wt, BuildRoot: filepath.Join(work, "build"), ReportDir: filepath.Join(work, "reports"),
		MaxLevel: maxLevel, Log: h.log,
	}
	return h
}

func (h *harness) run(spec synth.Spec) *Result {
	h.t.Helper()
	res, err := Run(context.Background(), h.cfg, Job{Spec: spec, Cases: CasesFromSpec(spec)})
	if err != nil {
		h.t.Fatalf("Run: %v\nlog:\n%s", err, h.log)
	}
	h.t.Logf("stop=%s attempts=%d repairs=%d restarts=%d replans=%d tools=%d modes=%v usd=%.4f memory=%q",
		res.Stop, res.Attempts, res.Repairs, res.Restarts, res.Replans, res.ToolCalls, res.Modes, res.USD, res.Memory)
	return res
}

func (h *harness) ops(id string) []string {
	h.t.Helper()
	log, err := h.store.LoadSession(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, s := range log.Steps {
		out = append(out, s.Op)
	}
	return out
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func contains(xs []string, x string) bool {
	return slices.Contains(xs, x)
}

func countPrefix(xs []string, p string) int {
	n := 0
	for _, x := range xs {
		if strings.HasPrefix(x, p) {
			n++
		}
	}
	return n
}

type StaticCharacterizer struct{ Brief *synth.Brief }

func (s StaticCharacterizer) Characterize(_ context.Context, sp synth.Spec) (*synth.Brief, error) {
	if s.Brief == nil {
		return nil, errors.New("agent: StaticCharacterizer has no brief")
	}
	b := *s.Brief
	b.Spec = sp
	return &b, nil
}

type ValidatorFunc func(ctx context.Context, in ValidationInput) (validate.Report, error)

func (f ValidatorFunc) Validate(ctx context.Context, in ValidationInput) (validate.Report, error) {
	return f(ctx, in)
}
