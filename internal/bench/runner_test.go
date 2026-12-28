package bench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var fakeValidator = ValidatorFunc(func(ctx context.Context, t Task, a Attempt) (Verdict, error) {
	switch {
	case a.Patch == "":
		return Verdict{FailureKind: "apply", Detail: "empty patch"}, nil
	case strings.Contains(a.Patch, "INFRA"):
		return Verdict{}, errors.New("build sandbox unavailable")
	case strings.Contains(a.Patch, "LIAR"):
		return Verdict{Passed: true}, nil
	case strings.Contains(a.Patch, "PASS"):
		return Verdict{Compiled: true, Passed: true}, nil
	default:
		return Verdict{Compiled: true, FailureKind: "wrong_result"}, nil
	}
})

type scripted struct {
	name string
	by   map[string]Attempt
}

func (s scripted) Name() string { return s.name }
func (s scripted) Run(ctx context.Context, t Task) (Attempt, error) {
	if t.ID == "panic" {
		panic("boom")
	}
	return s.by[t.ID], nil
}

func tickClock() func() time.Time {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return func() time.Time { now = now.Add(time.Second); return now }
}

var fakeTasks = []Task{
	{ID: "e1", Kind: KindMasked, Difficulty: Easy},
	{ID: "e2", Kind: KindMasked, Difficulty: Easy},
	{ID: "h1", Kind: KindMasked, Difficulty: Hard},
	{ID: "m1", Kind: KindMissing},
}

func TestRunnerTable(t *testing.T) {
	smart := scripted{name: "smart", by: map[string]Attempt{
		"e1": {Patch: "PASS", Tokens: Tokens{Input: 100, Output: 50}, CostUSD: 0.01, ToolCalls: 4, RepairIterations: 1},
		"e2": {Patch: "PASS", Tokens: Tokens{Input: 200, Output: 50, CacheRead: 10}, CostUSD: 0.03, ToolCalls: 6, RepairIterations: 0, HumanInterventions: 1},
		"h1": {Patch: "wrong", Tokens: Tokens{Input: 1000, Output: 500}, CostUSD: 0.10, ToolCalls: 20, RepairIterations: 5, WallTime: 42 * time.Second},
		"m1": {Patch: "", Err: "budget exhausted", CostUSD: 0.06, ToolCalls: 10},
	}}
	recs := runOnce(t, &Runner{Validator: fakeValidator, Now: tickClock()}, []Agent{NoOp{}, smart}, fakeTasks)
	if len(recs) != 8 {
		t.Fatalf("got %d records, want 8", len(recs))
	}
	res := NewResults([]string{"masked", "missing"}, nil, recs)
	got := res.Markdown()
	want := `| Agent | Group | N | Acc_EXE | Acc_RES | Repair iters (mean) | Tool calls (mean) | Tokens | Cost ($) | $/success | Wall time (mean) | Human interventions | Agent errors | Infra errors |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| noop | all | 4 | 0.00% (0) | 0.00% (0) | 0.00 | 0.00 | 0 | 0.0000 | n/a | 1s | 0 | 0 | 0 |
| noop | kind=masked | 3 | 0.00% (0) | 0.00% (0) | 0.00 | 0.00 | 0 | 0.0000 | n/a | 1s | 0 | 0 | 0 |
| noop | kind=missing | 1 | 0.00% (0) | 0.00% (0) | 0.00 | 0.00 | 0 | 0.0000 | n/a | 1s | 0 | 0 | 0 |
| noop | difficulty=easy | 2 | 0.00% (0) | 0.00% (0) | 0.00 | 0.00 | 0 | 0.0000 | n/a | 1s | 0 | 0 | 0 |
| noop | difficulty=hard | 1 | 0.00% (0) | 0.00% (0) | 0.00 | 0.00 | 0 | 0.0000 | n/a | 1s | 0 | 0 | 0 |
| smart | all | 4 | 75.00% (3) | 50.00% (2) | 1.50 | 10.00 | 1910 | 0.2000 | 0.1000 | 11.25s | 1 | 1 | 0 |
| smart | kind=masked | 3 | 100.00% (3) | 66.67% (2) | 2.00 | 10.00 | 1910 | 0.1400 | 0.0700 | 14.667s | 1 | 0 | 0 |
| smart | kind=missing | 1 | 0.00% (0) | 0.00% (0) | 0.00 | 10.00 | 0 | 0.0600 | n/a | 1s | 0 | 1 | 0 |
| smart | difficulty=easy | 2 | 100.00% (2) | 100.00% (2) | 0.50 | 5.00 | 410 | 0.0400 | 0.0200 | 1s | 1 | 0 | 0 |
| smart | difficulty=hard | 1 | 100.00% (1) | 0.00% (0) | 5.00 | 20.00 | 1500 | 0.1000 | n/a | 42s | 0 | 0 | 0 |

` + Disclaimer + "\n"
	if got != want {
		t.Errorf("table mismatch\n got:\n%s\nwant:\n%s", got, want)
	}

	dir := t.TempDir()
	if err := res.Write(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	var back Results
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Records) != 8 || len(back.Summaries) != len(res.Summaries) {
		t.Fatalf("round trip lost data")
	}
	if back.Summaries[0].CostPerSuccess != nil {
		t.Error("noop cost per success should be null")
	}
	if c := back.Summaries[5].CostPerSuccess; c == nil || *c != 0.1 {
		t.Errorf("smart cost per success = %v, want 0.1", c)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "results.md"))
	if string(md) != want {
		t.Error("results.md differs from Markdown()")
	}
}

func TestRunnerFailures(t *testing.T) {
	ag := scripted{name: "flaky", by: map[string]Attempt{
		"infra": {Patch: "INFRA"},
		"liar":  {Patch: "LIAR"},
	}}
	tasks := []Task{{ID: "infra", Kind: KindMasked}, {ID: "liar", Kind: KindMasked}, {ID: "panic", Kind: KindMasked}}
	recs := runOnce(t, &Runner{Validator: fakeValidator, Now: tickClock()}, []Agent{ag}, tasks)
	if recs[0].InfraErr == "" || recs[0].Verdict.Compiled {
		t.Errorf("validator error not recorded as infra failure: %+v", recs[0])
	}
	if recs[1].Verdict.Passed || recs[1].InfraErr == "" {
		t.Errorf("passed-without-compiled not rejected: %+v", recs[1])
	}
	if !strings.Contains(recs[2].Attempt.Err, "agent panic: boom") {
		t.Errorf("panic not captured: %+v", recs[2].Attempt)
	}
	s := Summarize(recs)[0]
	if s.InfraErrors != 2 || s.AgentErrors != 1 || s.Passed != 0 {
		t.Errorf("summary: %+v", s)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err := (&Runner{Validator: fakeValidator}).RunSchedule(ctx, []Agent{NoOp{}}, tasks, ScheduleOptions{Attempts: 1}); err == nil && out.Status == StatusComplete {
		t.Errorf("cancelled run completed: %+v", out)
	}
	if _, err := (&Runner{}).RunSchedule(context.Background(), nil, nil, ScheduleOptions{Attempts: 1}); err == nil {
		t.Error("runner without validator accepted")
	}
}

func TestNoOpOverSuites(t *testing.T) {
	var tasks []Task
	var names []string
	for _, s := range loadAll(t) {
		tasks = append(tasks, s.Tasks...)
		names = append(names, s.Name)
	}
	recs := runOnce(t, &Runner{Validator: fakeValidator}, []Agent{NoOp{}}, tasks)
	res := NewResults(names, nil, recs)
	all := res.Summaries[0]
	if all.Group != "all" || all.N != len(tasks) || all.Compiled != 0 || all.Passed != 0 {
		t.Errorf("noop summary: %+v", all)
	}
	t.Logf("\n%s", res.Markdown())
}

func runOnce(t *testing.T, r *Runner, agents []Agent, tasks []Task) []Record {
	t.Helper()
	out, err := r.RunSchedule(context.Background(), agents, tasks, ScheduleOptions{Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	return out.Records
}
