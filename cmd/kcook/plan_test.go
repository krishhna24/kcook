package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/plan"
)

func planFixture() (*index.Index, []engine.Registration, characterize.Request) {
	s := func(file string, kind index.SymbolKind, name string, line int, static bool) index.Symbol {
		return index.Symbol{ID: index.NewSymbolID(file, kind, name, line), Name: name, Kind: kind, File: file, StartLine: line, EndLine: line, Static: static}
	}
	ix := index.NewFromParts("/repo", []index.File{{Path: "src/sqliteInt.h"}, {Path: "src/date.c"}, {Path: "src/func.c"}}, []index.Symbol{
		s("src/sqliteInt.h", index.KindMacro, "PURE_DATE", 1, false),
		s("src/sqliteInt.h", index.KindProto, "sqlite3_result_text", 2, false),
		s("src/date.c", index.KindFunc, "isDate", 10, true),
		s("src/date.c", index.KindFunc, "computeYMD", 20, true),
		s("src/func.c", index.KindFunc, "instrFunc", 10, true),
	}, nil, nil)
	regs := []engine.Registration{{SQLName: "date", Macro: "PURE_DATE", Table: "aDateTimeFuncs", File: "src/date.c", Line: 30}}
	task, err := characterize.LoadTask(filepath.Join("..", "..", "testdata", "tasks", "yearweek.yaml"))
	if err != nil {
		panic(err)
	}
	return ix, regs, task.Request()
}

func unit(file string, refs ...string) plan.Unit {
	return plan.Unit{
		File: file, Symbol: "yearweekFunc", Kind: plan.KindNew, Description: "callback", Steps: []string{"parse", "format"},
		ReferencedSymbols: refs, Guards: []string{}, Registration: &plan.Registration{Table: "aDateTimeFuncs", Line: "PURE_DATE(yearweek, -1, 0, 0, yearweekFunc),"},
	}
}

func scripted(plans map[plan.StrategyID]plan.Plan) llm.Client {
	return llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		for id, p := range plans {
			if strings.Contains(req.Messages[0].Content, `strategy "`+string(id)+`"`) {
				b, _ := json.Marshal(struct {
					Strategy plan.StrategyID `json:"strategy"`
					Summary  string          `json:"summary"`
					Units    []plan.Unit     `json:"units"`
				}{id, p.Summary, p.Units})
				return llm.Response{Content: string(b), StopReason: llm.StopEndTurn, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5}}, nil
			}
		}
		return llm.Response{StopReason: llm.StopRefusal}, nil
	})
}

func defaultPlans() map[plan.StrategyID]plan.Plan {
	return map[plan.StrategyID]plan.Plan{
		plan.ReuseSibling:     {Summary: "follow dateFunc", Units: []plan.Unit{unit("src/date.c", "isDate", "computeYMD", "sqlite3_result_text", "madeUp")}},
		plan.NewHelperScratch: {Summary: "next to instr", Units: []plan.Unit{unit("src/func.c", "isDate", "madeUp")}},
	}
}

func newRun(t *testing.T, c llm.Client) planRun {
	ix, regs, req := planFixture()
	return planRun{
		Request: req, Report: &characterize.Report{Request: req}, Index: ix, Regs: regs, Client: c,
		Gen: plan.Options{Sequential: true}, SessionDir: t.TempDir(), Out: &strings.Builder{}, In: strings.NewReader(""),
		Now: func() time.Time { return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC) },
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestPlanWritesSessionWithoutApproving(t *testing.T) {
	r := newRun(t, scripted(defaultPlans()))
	if err := runPlan(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	out := r.Out.(*strings.Builder).String()
	for _, want := range []string{"some plans failed", "reuse-scratch", "| 1 | reuse-sibling", "rejected", "every plan was rejected by the index", "use --pick K"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, f := range []string{"request.json", "report.json", "scores.json", "scores.jsonl", "calls.jsonl", "summary.md", "plans/plan-1-reuse-sibling.json", "plans/plan-2-newhelper-scratch.json"} {
		if _, err := os.Stat(filepath.Join(r.SessionDir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(r.SessionDir, "approved.json")); err == nil {
		t.Fatal("approved without --approve")
	}
	var scores []plan.ScoreCard
	readJSON(t, filepath.Join(r.SessionDir, "scores.json"), &scores)
	if len(scores) != 2 || scores[0].R != 1 || scores[0].Kept || scores[1].Kept || scores[0].Rejected == "" {
		t.Fatalf("scores = %+v", scores)
	}
	log, _ := os.ReadFile(filepath.Join(r.SessionDir, "scores.jsonl"))
	calls, _ := os.ReadFile(filepath.Join(r.SessionDir, "calls.jsonl"))
	if strings.Count(string(log), "\n") != 2 || strings.Count(string(calls), "\n") != 3 || !strings.Contains(string(calls), "refusal") {
		t.Fatalf("log:\n%s\ncalls:\n%s", log, calls)
	}
}

func TestPlanApprove(t *testing.T) {
	r := newRun(t, scripted(defaultPlans()))
	r.Approve, r.Pick = true, 1
	if err := runPlan(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	var a approval
	readJSON(t, filepath.Join(r.SessionDir, "approved.json"), &a)
	if a.Plan.Strategy != plan.ReuseSibling || !a.Cleaned || a.Edited || a.FromPlanID == a.PlanID {
		t.Fatalf("approval = %+v", a)
	}
	if refs := a.Plan.Units[0].ReferencedSymbols; len(refs) != 3 || a.Score.V1 != 0 || !strings.Contains(a.Diff, "-madeUp") {
		t.Fatalf("refs %v score %+v diff %q", refs, a.Score, a.Diff)
	}
	if a.ApprovedAt != "2026-12-29T12:00:00Z" || len(a.Candidates) != 2 || a.Weights != plan.DefaultWeights {
		t.Fatalf("approval = %+v", a)
	}
}

func TestPlanEditThenAsk(t *testing.T) {
	for _, answer := range []string{"y\n", "n\n"} {
		r := newRun(t, scripted(defaultPlans()))
		r.Edit = true
		r.Pick = 2
		r.In = strings.NewReader(answer)
		r.Editor = func(path string) error {
			b, _ := os.ReadFile(path)
			return os.WriteFile(path, []byte(strings.ReplaceAll(string(b), `"src/func.c"`, `"src/date.c"`)), 0o644)
		}
		if err := runPlan(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		out := r.Out.(*strings.Builder).String()
		if !strings.Contains(out, "edited plan 2: R 0.200 →") || !strings.Contains(out, "+ src/date.c yearweekFunc") || !strings.Contains(out, "[y/N]") {
			t.Fatalf("output:\n%s", out)
		}
		_, err := os.Stat(filepath.Join(r.SessionDir, "approved.json"))
		if answer == "y\n" {
			var a approval
			readJSON(t, filepath.Join(r.SessionDir, "approved.json"), &a)
			if !a.Edited || a.Plan.Units[0].File != "src/date.c" || a.Plan.Meta == nil || !a.Plan.Meta.Edited || a.Score.V2 != 0 {
				t.Fatalf("approval = %+v", a)
			}
		} else if err == nil || !strings.Contains(out, "not approved") {
			t.Fatal("approved after answering n")
		}
	}
}

func TestPlanErrors(t *testing.T) {
	r := newRun(t, scripted(defaultPlans()))
	r.Pick, r.Approve = 7, true
	if err := runPlan(context.Background(), r); err == nil || !strings.Contains(err.Error(), "--pick 7") {
		t.Fatalf("err = %v", err)
	}

	r = newRun(t, scripted(nil))
	if err := runPlan(context.Background(), r); !errors.Is(err, plan.ErrUnusableReply) {
		t.Fatalf("err = %v", err)
	}

	r = newRun(t, scripted(defaultPlans()))
	r.Edit, r.Approve, r.Pick = true, true, 1
	r.Editor = func(path string) error { return os.WriteFile(path, []byte(`{"strategy":"x"}`), 0o644) }
	if err := runPlan(context.Background(), r); err == nil || !strings.Contains(err.Error(), "edited plan") {
		t.Fatalf("err = %v", err)
	}

	c, err := llm.New(llm.Options{ProviderName: "anthropic", Mode: llm.ModeReplay, CassetteDir: t.TempDir(), CapUSD: 1, Prices: llm.AnthropicPrices()})
	if err != nil {
		t.Fatal(err)
	}
	r = newRun(t, c)
	if err := runPlan(context.Background(), r); !errors.Is(err, llm.ErrCassetteMiss) || c.Spent() != 0 {
		t.Fatalf("err = %v, spent %v", err, c.Spent())
	}
}

func TestPlanAllRejectedApprovesNothing(t *testing.T) {
	r := newRun(t, scripted(defaultPlans()))
	r.Approve = true
	if err := runPlan(context.Background(), r); err == nil || !strings.Contains(err.Error(), "no plan to approve") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.SessionDir, "approved.json")); err == nil {
		t.Fatal("approved a rejected plan")
	}
}

func TestPlanCommandRegistered(t *testing.T) {
	cmd, _, err := rootCmd().Find([]string{"plan"})
	if err != nil || cmd.Name() != "plan" {
		t.Fatalf("%v %v", cmd, err)
	}
	for _, f := range []string{"task", "n", "approve", "edit", "pick", "session-dir", "provider", "budget-usd", "replay", "record", "script", "ranker", "report"} {
		if cmd.Flags().Lookup(f) == nil {
			t.Errorf("missing --%s", f)
		}
	}
	if cmd.Flags().Lookup("provider").DefValue != "fake" || cmd.Flags().Lookup("ranker").DefValue != "view" {
		t.Fatal("the default provider must be fake (no live calls) and the ranker view (as kcook characterize)")
	}
	root := rootCmd()
	root.SetArgs([]string{"plan"})
	root.SetOut(&strings.Builder{})
	root.SetErr(&strings.Builder{})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--task") {
		t.Fatalf("err = %v", err)
	}
}
