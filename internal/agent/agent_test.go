package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

var sqliteAdapter = sqlite.Adapter{}

func TestRunL1RepairsUndeclaredIdentifier(t *testing.T) {
	start := time.Now()
	h := newHarness(t, 100, nil, reply(typoBody), reply(goodBody))
	res := h.run(twiceSpec())
	t.Logf("wall time %s", time.Since(start).Round(time.Millisecond))
	if !res.Passed || res.Repairs != 1 || res.Attempts != 1 {
		t.Fatalf("result %+v\nlog:\n%s", res, h.log)
	}
	if res.Status != store.SessionSucceeded {
		t.Errorf("status %s", res.Status)
	}
	reqs := h.fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d LLM calls", len(reqs))
	}
	repairPrompt := reqs[1].Messages[0].Content
	for _, want := range []string{"undeclared_identifier", "sqlite3_value_itn", "close to the unknown ones: sqlite3_value_int", "## Your previous code"} {
		if !strings.Contains(repairPrompt, want) {
			t.Errorf("repair prompt lacks %q:\n%s", want, repairPrompt)
		}
	}
	if !strings.Contains(res.Diff, "+    FUNCTION(twice, 1, 0, 0, twiceFunc ),") || !strings.Contains(res.Diff, "2*sqlite3_value_int(argv[0])") {
		t.Errorf("final diff:\n%s", res.Diff)
	}
	if strings.Contains(res.Diff, "sqlite3_value_itn") {
		t.Error("final diff still has the first attempt")
	}
	if !strings.Contains(res.Memory, "not stored: quality gate") {
		t.Errorf("memory decision %q", res.Memory)
	}
	ops := h.ops(res.SessionID)
	for _, op := range []string{OpCharacterize, OpRetrieve, OpPlan, OpSynthesize, OpValidate, OpRepair, "llm:" + OpSynthesize, "llm:" + OpRepair} {
		if !contains(ops, op) {
			t.Errorf("no %s step in %v", op, ops)
		}
	}
	log, _ := h.store.LoadSession(context.Background(), res.SessionID)
	if len(log.Validations) == 0 || log.Validations[0].Stage != "syntax" || log.Validations[0].Verdict != "fail" {
		t.Errorf("validations %+v", log.Validations)
	}
	md := mustRead(t, filepath.Join(res.ReportDir, "report.md"))
	if !strings.Contains(md, res.SessionID) || !strings.Contains(md, "twiceFunc") {
		t.Errorf("report.md:\n%s", md)
	}
	if _, err := os.Stat(filepath.Join(res.ReportDir, "report.html")); err != nil {
		t.Error(err)
	}
	if tj := mustRead(t, filepath.Join(res.ReportDir, "trajectory.json")); !strings.Contains(tj, `"op": "repair"`) {
		t.Errorf("trajectory.json:\n%s", tj)
	}
	if _, err := os.Stat(res.Workspace.Root); !os.IsNotExist(err) {
		t.Error("worktree not removed")
	}
}

func TestRunStopsWhenDollarBudgetIsExhausted(t *testing.T) {
	steps := []llm.FakeStep{llm.Reply(reply(typoBody).Response.Content, llm.Usage{InputTokens: 1200, OutputTokens: 1500}), reply(goodBody)}
	h := newHarness(t, 0.15, nil, steps...)
	res := h.run(twiceSpec())
	if res.Passed || !strings.HasPrefix(res.Stop, "budget: dollars") {
		t.Fatalf("stop %q\nlog:\n%s", res.Stop, h.log)
	}
	if res.Status != store.SessionFailed {
		t.Errorf("status %s", res.Status)
	}
	if h.fake.Remaining() != 1 {
		t.Errorf("the refused call reached the provider (%d scripted replies left)", h.fake.Remaining())
	}
	if h.budget.Spent() > 0.15 {
		t.Errorf("spent $%.4f over the cap", h.budget.Spent())
	}
	md := mustRead(t, filepath.Join(res.ReportDir, "report.md"))
	if !strings.Contains(md, "failed") {
		t.Errorf("report does not show the failed session:\n%s", md)
	}
	log, _ := h.store.LoadSession(context.Background(), res.SessionID)
	refused := false
	for _, s := range log.Steps {
		if strings.HasPrefix(s.Op, "llm:") && strings.Contains(s.Error, "budget exceeded") {
			refused = true
			if s.USD == nil || *s.USD != 0 {
				t.Errorf("refused call priced %v, want $0", s.USD)
			}
		}
	}
	if !refused {
		t.Error("the refused call was not recorded")
	}
}

func TestRunStopsOnToolBudget(t *testing.T) {
	h := newHarness(t, 100, nil, reply(typoBody), reply(typoBody), reply(typoBody))
	h.cfg.Limits.MaxToolCalls = 5
	res := h.run(twiceSpec())
	if !strings.HasPrefix(res.Stop, "budget: tool calls") || res.ToolCalls != 5 {
		t.Fatalf("stop %q after %d tool calls", res.Stop, res.ToolCalls)
	}
}

func TestRunStopsOnWallTime(t *testing.T) {
	slow := ValidatorFunc(func(ctx context.Context, _ ValidationInput) (validate.Report, error) {
		<-ctx.Done()
		return validate.Report{}, nil
	})
	h := newHarness(t, 100, slow, reply(goodBody))
	h.cfg.Limits.WallTime = 200 * time.Millisecond
	res := h.run(twiceSpec())
	if !strings.HasPrefix(res.Stop, "budget: wall time") || res.Status != store.SessionFailed {
		t.Fatalf("stop %q status %s", res.Stop, res.Status)
	}
	if res.ReportDir == "" {
		t.Fatal("no report")
	}
}

func failingValidator(calls *atomic.Int32, names func(int) string) Validator {
	return ValidatorFunc(func(_ context.Context, in ValidationInput) (validate.Report, error) {
		n := int(calls.Add(1))
		name := names(n)
		return validate.Report{Verdict: validate.VerdictFail, Stages: []validate.StageResult{
			{Stage: validate.StageSyntax, Level: validate.L1, Status: validate.StatusPass},
			{Stage: validate.StageBuild, Level: validate.L2, Status: validate.StatusPass},
			{Stage: validate.StageSQL, Level: validate.L3, Status: validate.StatusFail, Failures: []validate.Failure{{
				Stage: validate.StageSQL, Level: validate.L3, Kind: validate.KindWrongResult, Symbol: name,
				Message: name + `: got "5", want "4"`,
			}}},
		}}, nil
	})
}

func TestRunOscillationReplansThenRestarts(t *testing.T) {
	var calls atomic.Int32
	names := func(n int) string {
		if n <= 2 {
			return "example 1"
		}
		return fmt.Sprintf("case-%d", n)
	}
	var steps []llm.FakeStep
	for range 12 {
		steps = append(steps, reply(goodBody))
	}
	h := newHarness(t, 100, failingValidator(&calls, names), steps...)
	h.cfg.Limits = Limits{MaxRepairs: 3, MaxReplans: 1, MaxRestarts: 1}
	res := h.run(twiceSpec())
	if res.Passed || !strings.HasPrefix(res.Stop, "exhausted") {
		t.Fatalf("stop %q", res.Stop)
	}
	if res.Replans != 1 || res.Restarts != 1 || res.Attempts != 3 {
		t.Fatalf("replans %d restarts %d attempts %d", res.Replans, res.Restarts, res.Attempts)
	}
	if got := len(h.fake.Requests()); got != 10 {
		t.Errorf("%d LLM calls, want 10", got)
	}
	if res.Plan.Strategy != "anchor:lengthFunc" {
		t.Errorf("re-plan kept strategy %s", res.Plan.Strategy)
	}
	ops := h.ops(res.SessionID)
	if !contains(ops, OpReplan) {
		t.Errorf("no re-plan step: %v", ops)
	}
	if n := countPrefix(ops, "llm:"); n != 10 {
		t.Errorf("%d recorded LLM steps, want 10", n)
	}
	reqs := h.fake.Requests()
	fresh := reqs[2].Messages[0].Content
	for _, want := range []string{"## Lessons from earlier attempts", "Start over with a different approach", "`SELECT twice(2);` → 4 / 5"} {
		if !strings.Contains(fresh, want) {
			t.Errorf("fresh-attempt prompt lacks %q:\n%s", want, fresh)
		}
	}
	if strings.Contains(fresh, "## Your previous code") {
		t.Error("a fresh attempt must not carry the previous code")
	}
	if !strings.Contains(reqs[1].Messages[0].Content, "| `SELECT twice(2);` | 4 | 5 |") {
		t.Errorf("repair prompt has no input/expected/got row:\n%s", reqs[1].Messages[0].Content)
	}
	if res.Modes[0] != synth.ModeTemplate || res.Modes[len(res.Modes)-1] != synth.ModeFree {
		t.Errorf("modes %v", res.Modes)
	}
}

func fullPass() validate.Report {
	st := func(s validate.Stage) validate.StageResult {
		return validate.StageResult{Stage: s, Level: s.Level(), Status: validate.StatusPass}
	}
	return validate.Report{Verdict: validate.VerdictPass, Stages: []validate.StageResult{
		st(validate.StageSyntax), st(validate.StageCompliance), st(validate.StageBuild), st(validate.StageSQL),
	}}
}

func TestRunMemoryGateStoresAndRetrieves(t *testing.T) {
	var calls atomic.Int32
	v := ValidatorFunc(func(_ context.Context, in ValidationInput) (validate.Report, error) {
		if calls.Add(1) == 1 {
			return validate.Report{Verdict: validate.VerdictFail, Stages: []validate.StageResult{{
				Stage: validate.StageSyntax,
				Level: validate.L1, Status: validate.StatusFail, Failures: []validate.Failure{{
					Stage: validate.StageSyntax, Level: validate.L1,
					Kind: validate.KindUndeclared, File: "src/func.c", Line: 22, Symbol: "sqlite3_value_itn",
					Message: "implicit declaration of function 'sqlite3_value_itn'",
				}},
			}}}, nil
		}
		return fullPass(), nil
	})
	h := newHarness(t, 100, v, reply(typoBody), reply(goodBody), replyFor("thrice", typoBody), replyFor("thrice", goodBody))
	res := h.run(twiceSpec())
	if !res.Passed || !strings.Contains(res.Memory, "solution stored") || !strings.Contains(res.Memory, "1 of 1 fix(es) stored") {
		t.Fatalf("memory %q (stop %s)", res.Memory, res.Stop)
	}
	sols, _ := h.store.AllSolutions(context.Background())
	if len(sols) != 1 || sols[0].SQLName != "twice" || !strings.Contains(sols[0].Code, "twiceFunc") || len(sols[0].Trajectory) == 0 ||
		!contains(sols[0].RefNames, "sqlite3_value_int") {
		t.Fatalf("solutions %+v", sols)
	}

	calls.Store(0)
	h.cfg.SessionID = "second"
	thrice := twiceSpec()
	thrice.Name = "thrice"
	res2 := h.run(thrice)
	if !res2.Passed {
		t.Fatalf("second run: %s", res2.Stop)
	}
	reqs := h.fake.Requests()
	first := reqs[2].Messages[0].Content
	if !strings.Contains(first, "## Verified solutions of similar functions") || !strings.Contains(first, "### twice (scalar)") {
		t.Errorf("exemplar not in prompt:\n%s", first)
	}
	repair := reqs[3].Messages[0].Content
	if !strings.Contains(repair, "How the same kind of failure was fixed before") || !strings.Contains(repair, "+  sqlite3_result_int(context, 2*sqlite3_value_int(argv[0]));") {
		t.Errorf("fix memory not in repair prompt:\n%s", repair)
	}
	if !contains(h.ops(res2.SessionID), OpRetrieve) {
		t.Error("no retrieve-memory step")
	}
}

func TestRunRejectsIncompleteConfig(t *testing.T) {
	_, err := Run(context.Background(), Config{}, Job{})
	if err == nil || !strings.Contains(err.Error(), "Characterizer") {
		t.Fatalf("err %v", err)
	}
}

func TestFeedbackRowsAndRouting(t *testing.T) {
	cases := CasesFromSpec(twiceSpec())
	rep := validate.Report{Verdict: validate.VerdictFail, Stages: []validate.StageResult{{
		Stage: validate.StageSQL, Status: validate.StatusFail,
		Failures: []validate.Failure{
			{Stage: validate.StageSQL, Kind: validate.KindWrongResult, Symbol: "example 1", Message: `example 1: got "5", want "4"`},
			{Stage: validate.StageSQL, Kind: validate.KindCrash, Symbol: "example 2", Message: "example 2: engine killed by signal: segmentation fault"},
		},
	}}}
	o := classify(rep, validate.L3)
	if o.Class != validate.KindWrongResult || o.Fingerprint != "wrong_result:example 1" || o.Passed {
		t.Fatalf("outcome %+v", o)
	}
	fb := buildFeedback(o, cases, nil, miniBrief(), synth.Unit{Callback: "twiceFunc", Table: "aBuiltinFunc"})
	if len(fb.Rows) != 2 || fb.Rows[0] != (synth.Row{Input: "SELECT twice(2);", Expected: "4", Got: "5"}) ||
		!strings.HasPrefix(fb.Rows[1].Got, "crash:") || fb.Rows[1].Expected != "NULL" {
		t.Fatalf("rows %+v", fb.Rows)
	}
	reg := classify(validate.Report{Verdict: validate.VerdictFail, Stages: []validate.StageResult{{
		Stage: validate.StageSQL, Status: validate.StatusFail,
		Failures: []validate.Failure{{Kind: validate.KindRegistrationMissing, Symbol: "example 1", Message: "function twice is not registered"}},
	}}}, validate.L3)
	fb = buildFeedback(reg, cases, nil, miniBrief(), synth.Unit{Callback: "twiceFunc", Table: "aBuiltinFunc"})
	if !strings.Contains(fb.Note, "FUNCTION(abs,") || !strings.Contains(fb.Note, "aBuiltinFunc") {
		t.Errorf("registration note %q", fb.Note)
	}
	l1 := validate.Report{Verdict: validate.VerdictIncomplete, Stages: []validate.StageResult{
		{Stage: validate.StageSyntax, Level: validate.L1, Status: validate.StatusPass},
		{Stage: validate.StageBuild, Level: validate.L2, Status: validate.StatusSkip, Reason: "above MaxLevel L1"},
	}}
	if !passed(l1, validate.L1) || passed(l1, validate.L3) {
		t.Error("level-aware pass rule wrong")
	}
}

func TestLineDiffAndDistill(t *testing.T) {
	d := lineDiff("a\nb\nc", "a\nB\nc")
	if d != "+B\n-b\n" && d != "-b\n+B\n" {
		t.Fatalf("diff %q", d)
	}
	s := distill([]attemptRecord{{
		Attempt: 1, Mode: synth.ModeTemplate, Outcome: Outcome{Summary: "1 failure(s)"},
		Rows: []synth.Row{{Input: "SELECT f(1);", Expected: "2", Got: "3"}},
	}})
	if !strings.Contains(s, "attempt 1, fresh synthesis (template mode)") || !strings.Contains(s, "`SELECT f(1);` → 2 / 3") {
		t.Fatalf("summary:\n%s", s)
	}
}

func TestRegistrationRowAndShape(t *testing.T) {
	if got := registrationRow("FUNCTION(abs,     1, 0, 0, absFunc    ),", "twice", 1, "twiceFunc"); got != "FUNCTION(twice, 1, 0, 0, twiceFunc)," {
		t.Errorf("row %q", got)
	}
	if got := registrationRow("PURE_DATE(date, -1, 0, 0, dateFunc ),", "yearweek", -1, "yearweekFunc"); got != "PURE_DATE(yearweek, -1, 0, 0, yearweekFunc)," {
		t.Errorf("row %q", got)
	}
	s, ok := SQLiteShape("PURE_DATE(yearweek, -1, 0, 0, yearweekFunc),")
	if !ok || s.SQLName != "yearweek" || s.NArg != -1 || !s.TimeDependent {
		t.Errorf("shape %+v", s)
	}
}
