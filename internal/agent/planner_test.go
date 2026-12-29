package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/plan"
	"github.com/krishhna24/kcook/internal/synth"
)

const planJSON = `{"strategy":"newhelper-scratch","summary":"double the integer argument in a helper",
"units":[
 {"file":"src/func.c","symbol":"twiceOf","kind":"new","signature":"static int twiceOf(int x)",
  "description":"return 2*x","steps":["multiply by two"],"referenced_symbols":[],"guards":[],"registration":null},
 {"file":"src/func.c","symbol":"twiceFunc","kind":"new",
  "signature":"static void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv)",
  "description":"SQL entry point","steps":["NULL in, NULL out","return twiceOf(x)"],
  "referenced_symbols":["sqlite3_value_int","sqlite3_result_int","sqlite3_value_type"],"guards":[],
  "registration":{"table":"aBuiltinFunc","line":"FUNCTION(twice, 1, 0, 0, twiceFunc ),"}}]}`

func TestRunWithM3PlanAdapter(t *testing.T) {
	helper := llm.Reply("```c callback\nstatic int twiceOf(int x){ return 2*x; }\n```\n", llm.Usage{InputTokens: 900, OutputTokens: 40})
	callback := llm.Reply("```c callback\nstatic void twiceFunc(sqlite3_context *context, int argc, sqlite3_value **argv){\n"+
		"  (void)argc;\n  if( sqlite3_value_type(argv[0])==SQLITE_NULL ){ sqlite3_result_null(context); return; }\n"+
		"  sqlite3_result_int(context, twiceOf(sqlite3_value_int(argv[0])));\n}\n```\n"+
		"```c registration\nFUNCTION(twice, 1, 0, 0, twiceFunc ),\n```\n", llm.Usage{InputTokens: 1200, OutputTokens: 120})
	h := newHarness(t, 100, nil, llm.Reply(planJSON, llm.Usage{InputTokens: 2000, OutputTokens: 400}), helper, callback)
	ix, err := index.Build(context.Background(), h.cfg.Repo.Root, index.Options{})
	if err != nil {
		t.Fatal(err)
	}
	regs, err := sqliteAdapter.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.Planner = &PlanAdapter{Index: ix, Registrations: regs, Options: plan.Options{N: 1, Strategies: []plan.StrategyID{plan.NewHelperScratch}}}
	res := h.run(twiceSpec())
	if !res.Passed {
		t.Fatalf("stop %s\n%s", res.Stop, h.log)
	}
	if res.Plan.Strategy != string(plan.NewHelperScratch) || len(res.Plan.Units) != 2 || res.Plan.Score <= 0 {
		t.Fatalf("plan %+v", res.Plan)
	}
	if i, j := strings.Index(res.Diff, "twiceOf(int x)"), strings.Index(res.Diff, "static void twiceFunc"); i < 0 || j < i {
		t.Errorf("helper must precede the callback:\n%s", res.Diff)
	}
	reqs := h.fake.Requests()
	if len(reqs) != 3 || reqs[0].Model != h.cfg.Model || len(reqs[0].JSONSchema) == 0 {
		t.Fatalf("%d requests; first %+v", len(reqs), reqs[0].Model)
	}
	if !contains(h.ops(res.SessionID), "llm:"+OpPlan) {
		t.Errorf("plan call not recorded: %v", h.ops(res.SessionID))
	}
}

func TestPlanAdapterFallsBack(t *testing.T) {
	fake := llm.NewFake(llm.Reply("not json", llm.Usage{}))
	a := &PlanAdapter{Options: plan.Options{N: 1}}
	p, err := a.Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief(), LLM: fake, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Rationale, "M3 planner unusable (no usable plan") || p.Strategy != "anchor:absFunc" {
		t.Fatalf("plan %+v", p)
	}
	if _, err := convertPlan(plan.Plan{Units: []plan.Unit{{File: "src/func.c", Symbol: "x", Kind: plan.KindModify}}}, twiceSpec(), miniBrief()); err == nil {
		t.Error("modify units must be refused")
	}
}

func miniIndex(t *testing.T) (*index.Index, []engine.Registration) {
	t.Helper()
	r := miniRepo(t)
	ix, err := index.Build(context.Background(), r.Root, index.Options{})
	if err != nil {
		t.Fatal(err)
	}
	regs, err := sqliteAdapter.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	return ix, regs
}

func TestPlanAdapterRejectsPlanWithUnknownSymbols(t *testing.T) {
	ix, regs := miniIndex(t)
	bad := strings.Replace(planJSON, `"sqlite3_value_type"]`, `"sqlite3_value_type","sqlite3_value_twice_magic"]`, 1)
	var notes []string
	a := &PlanAdapter{
		Index: ix, Registrations: regs, Options: plan.Options{N: 1, Strategies: []plan.StrategyID{plan.NewHelperScratch}},
		Note: func(s string) { notes = append(notes, s) },
	}
	p, err := a.Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief(), LLM: llm.NewFake(llm.Reply(bad, llm.Usage{})), Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Strategy != "anchor:absFunc" || !strings.Contains(p.Rationale, "all 1 plan(s) rejected by the index") ||
		!strings.Contains(p.Rationale, "unknown_symbol sqlite3_value_twice_magic") {
		t.Fatalf("plan %+v", p)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "falling back to the single-unit planner") {
		t.Fatalf("notes %q", notes)
	}

	a = &PlanAdapter{Index: ix, Registrations: regs, Options: plan.Options{N: 1, Strategies: []plan.StrategyID{plan.NewHelperScratch}}}
	p, err = a.Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief(), LLM: llm.NewFake(llm.Reply(planJSON, llm.Usage{})), Model: "m"})
	if err != nil || p.Strategy != string(plan.NewHelperScratch) {
		t.Fatalf("good plan: %+v %v", p, err)
	}
}

func TestApprovedPlanner(t *testing.T) {
	approved, err := plan.Parse([]byte(planJSON))
	if err != nil {
		t.Fatal(err)
	}
	ap := ApprovedPlanner{Approved: approved}
	p, err := ap.Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief()})
	if err != nil || len(p.Units) != 2 || !strings.HasPrefix(p.Rationale, "approved plan "+approved.ID()) {
		t.Fatalf("first plan %+v %v", p, err)
	}
	p, err = ap.Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief(), Replan: &Replan{Round: 1}})
	if err != nil || !strings.HasPrefix(p.Strategy, "anchor:") {
		t.Fatalf("re-plan %+v %v", p, err)
	}
	approved.Units[0].File, approved.Units[1].File = "src/other.c", "src/other.c"
	if _, err := (ApprovedPlanner{Approved: approved}).Plan(context.Background(), PlanInput{Spec: twiceSpec(), Brief: miniBrief()}); err == nil {
		t.Fatal("unanchored approved plan accepted")
	}
}

func TestAutoCharacterizerFallback(t *testing.T) {
	failing := characterizerFunc(func(context.Context, synth.Spec) (*synth.Brief, error) {
		return nil, errors.New("characterize: no related function")
	})
	var notes []string
	a := &AutoCharacterizer{Primary: failing, Fallback: StaticCharacterizer{Brief: miniBrief()}, Note: func(s string) { notes = append(notes, s) }}
	b, err := a.Characterize(context.Background(), twiceSpec())
	if err != nil || b == nil || len(notes) != 1 || !strings.Contains(notes[0], "no related function") {
		t.Fatalf("fallback: %v %q", err, notes)
	}
	notes = nil
	a.Primary = StaticCharacterizer{Brief: miniBrief()}
	if _, err := a.Characterize(context.Background(), twiceSpec()); err != nil || len(notes) != 0 {
		t.Fatalf("primary: %v %q", err, notes)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.Primary = characterizerFunc(func(ctx context.Context, _ synth.Spec) (*synth.Brief, error) { return nil, ctx.Err() })
	if _, err := a.Characterize(ctx, twiceSpec()); !errors.Is(err, context.Canceled) || len(notes) != 0 {
		t.Fatalf("cancelled: %v %q", err, notes)
	}
}

type characterizerFunc func(context.Context, synth.Spec) (*synth.Brief, error)

func (f characterizerFunc) Characterize(ctx context.Context, sp synth.Spec) (*synth.Brief, error) {
	return f(ctx, sp)
}
