package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/llm"
)

const repoRoot = "../.."

func miniSrc(t *testing.T) string {
	t.Helper()
	real := filepath.Join(repoRoot, "workspace", "sqlite")
	b, err := os.ReadFile(filepath.Join(real, "src", "func.c"))
	if err != nil {
		t.Skip("workspace/sqlite not present")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "VERSION"), []byte("3.55.0\n"))
	writeFile(t, filepath.Join(dir, "src", "func.c"), b)
	return dir
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func withFakeProvider(t *testing.T, f llm.Client) {
	t.Helper()
	old := fakeClient
	fakeClient = func() llm.Client { return f }
	t.Cleanup(func() { fakeClient = old })
}

func reverseMask(t *testing.T, src string, tk bench.Task) string {
	t.Helper()
	orig, err := os.ReadFile(filepath.Join(src, tk.Mask.File))
	if err != nil {
		t.Fatal(err)
	}
	res, err := bench.Mask(*tk.Mask, orig, bench.MaskRemove)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, a, res.Masked)
	writeFile(t, b, orig)
	out, _ := exec.Command("diff", "-u", "--label", "a/"+tk.Mask.File, "--label", "b/"+tk.Mask.File, a, b).Output()
	if len(out) == 0 {
		t.Fatal("empty reverse diff")
	}
	return string(out)
}

func loadMasked(t *testing.T, ids ...string) []bench.Task {
	t.Helper()
	s, err := bench.LoadSuite(filepath.Join(repoRoot, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []bench.Task
	for _, id := range ids {
		for _, tk := range s.Tasks {
			if tk.ID == id {
				out = append(out, tk)
			}
		}
	}
	return out
}

func TestBenchDryRun(t *testing.T) {
	src := miniSrc(t)
	ids := []string{"masked-abs", "masked-hex", "masked-upper"}
	tasks := loadMasked(t, ids...)
	good := reverseMask(t, src, tasks[0])
	fake := llm.NewFake(
		llm.Reply("```diff\n"+good+"```", llm.Usage{InputTokens: 4000, OutputTokens: 600}),
		llm.Reply("I cannot do that.", llm.Usage{InputTokens: 4000, OutputTokens: 10}),
		llm.Reply("```diff\n--- a/src/func.c\n+++ b/src/func.c\n@@ -1,1 +1,1 @@\n-no such line\n+x\n```", llm.Usage{InputTokens: 4000, OutputTokens: 50}),
		llm.Reply(good, llm.Usage{InputTokens: 4000, OutputTokens: 600}),
		llm.Reply("", llm.Usage{InputTokens: 4000}),
		llm.FakeStep{Err: context.DeadlineExceeded},
	)
	withFakeProvider(t, fake)
	out := t.TempDir()
	var stdout, progress bytes.Buffer
	o := benchOptions{
		Suite: "masked", Agents: "noop,direct", Attempts: 2, Tasks: strings.Join(ids, ","),
		LLM: llmFlags{Provider: "fake", BudgetUSD: 1}, Out: out, SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src,
		Validate: "dry", Timeout: bench.DefaultTimeout, Seed: 1, progressTo: &progress,
	}
	if err := runBench(context.Background(), &stdout, o); err != nil {
		t.Fatalf("%v\n%s", err, progress.String())
	}
	t.Logf("stdout:\n%s\nprogress:\n%s", stdout.String(), progress.String())
	if fake.Remaining() != 0 {
		t.Errorf("%d scripted replies unused", fake.Remaining())
	}
	for _, f := range []string{"results.md", "results.json", "stats.md", "stats.json"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Error(err)
		}
	}
	var res bench.Results
	b, _ := os.ReadFile(filepath.Join(out, "results.json"))
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2*2*3 {
		t.Fatalf("%d records", len(res.Records))
	}
	kinds := map[string]int{}
	for _, r := range res.Records {
		if r.Verdict.Compiled || r.Verdict.Passed {
			t.Errorf("dry run counted %s/%s as compiled", r.Agent, r.TaskID)
		}
		kinds[r.Agent+":"+r.Verdict.FailureKind]++
	}
	want := map[string]int{"noop:empty_patch": 6, "direct:dry_run": 2, "direct:empty_patch": 3, "direct:apply": 1}
	for k, n := range want {
		if kinds[k] != n {
			t.Errorf("%s: %d, want %d (all: %v)", k, kinds[k], n, kinds)
		}
	}
	var st bench.StatsReport
	b, _ = os.ReadFile(filepath.Join(out, "stats.json"))
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Comparisons) != 1 || st.Options.Baseline != "noop" || len(st.Tasks) != 6 {
		t.Errorf("stats: %d comparisons, baseline %q, %d task rows", len(st.Comparisons), st.Options.Baseline, len(st.Tasks))
	}
	md, _ := os.ReadFile(filepath.Join(out, "stats.md"))
	if !strings.Contains(string(md), bench.Disclaimer) || !strings.Contains(stdout.String(), "LLM spend $") {
		t.Error("report lacks the disclaimer or the spend line")
	}
	if _, err := os.Stat(filepath.Join(out, "work")); !os.IsNotExist(err) {
		t.Error("work dir left behind")
	}
	for _, r := range fake.Requests() {
		if strings.Contains(r.Messages[0].Content, "SELECT abs(") {
			t.Error("prompt contains a test case")
		}
	}
}

func TestBenchRefusals(t *testing.T) {
	src := miniSrc(t)
	base := benchOptions{
		Suite: "masked", Agents: "noop", Attempts: 1, Out: t.TempDir(), LLM: llmFlags{Provider: "fake", BudgetUSD: 1},
		SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src, Validate: "dry", progressTo: &bytes.Buffer{},
	}
	cases := map[string]func(*benchOptions){
		"anthropic without budget":   func(o *benchOptions) { o.LLM.Provider = "anthropic"; o.Agents = "direct" },
		"anthropic with zero budget": func(o *benchOptions) { o.LLM.Provider = "anthropic"; o.LLM.budgetSet = true; o.LLM.BudgetUSD = 0 },
		"unknown provider":           func(o *benchOptions) { o.LLM.Provider = "gpt" },
		"bad kcook planner":          func(o *benchOptions) { o.Agents = "kcook"; o.Planner = "nope" },
		"unknown agent":              func(o *benchOptions) { o.Agents = "gpt" },
		"unknown suite":              func(o *benchOptions) { o.Suite = "nope" },
		"unknown task":               func(o *benchOptions) { o.Tasks = "masked-nope" },
		"no out":                     func(o *benchOptions) { o.Out = "" },
		"contamination unsealed":     func(o *benchOptions) { o.Suite = "contamination" },
		"kcook on a non-git tree":    func(o *benchOptions) { o.Agents = "kcook"; o.Planner = "m3"; o.KcookLevel = "L1" },
	}
	for name, mut := range cases {
		o := base
		mut(&o)
		if err := runBench(context.Background(), &bytes.Buffer{}, o); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.HasPrefix(name, "anthropic") && !strings.Contains(err.Error(), "--budget-usd") {
			t.Errorf("%s: %v", name, err)
		}
	}
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	o := base
	o.LLM.Provider, o.Agents, o.LLM.BudgetUSD, o.LLM.budgetSet = "anthropic", "direct", 5, true
	if err := runBench(context.Background(), &bytes.Buffer{}, o); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Errorf("anthropic with budget and no key: %v", err)
	}
}

func TestBenchAnthropicReplay(t *testing.T) {
	src := miniSrc(t)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	out := t.TempDir()
	var stdout bytes.Buffer
	o := benchOptions{
		Suite: "masked", Agents: "direct", Attempts: 1, Tasks: "masked-abs", Out: out,
		LLM:       llmFlags{Provider: "anthropic", BudgetUSD: 1, budgetSet: true, Replay: t.TempDir(), anthropicModel: "claude-sonnet-5-6"},
		SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src, Validate: "dry", Timeout: bench.DefaultTimeout, Seed: 1,
		progressTo: &bytes.Buffer{},
	}
	if err := runBench(context.Background(), &stdout, o); err != nil {
		t.Fatal(err)
	}
	var res bench.Results
	b, _ := os.ReadFile(filepath.Join(out, "results.json"))
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 1 || !strings.Contains(res.Records[0].Attempt.Err, "no recorded cassette") || !strings.Contains(stdout.String(), "LLM spend $0.0000") {
		t.Fatalf("records %+v\n%s", res.Records, stdout.String())
	}
}

func TestBenchCommandFlags(t *testing.T) {
	root := rootCmd()
	root.SetArgs([]string{"bench", "--provider", "anthropic", "--agent", "direct", "--out", t.TempDir()})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	if err := root.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "--budget-usd") {
		t.Errorf("got %v", err)
	}
}

func TestBenchFullValidator(t *testing.T) {
	if os.Getenv("KCOOK_BENCH_FULL") != "1" {
		t.Skip("set KCOOK_BENCH_FULL=1 and KCOOK_SQLITE_SRC to build and run a real validation")
	}
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("KCOOK_SQLITE_SRC not set")
	}
	tasks := loadMasked(t, "masked-upper", "masked-octet_length")
	fake := llm.NewFake(
		llm.Reply("```diff\n"+reverseMask(t, src, tasks[0])+"```", llm.Usage{InputTokens: 1}),
		llm.Reply("```diff\n"+reverseMask(t, src, tasks[1])+"```", llm.Usage{InputTokens: 1}),
	)
	withFakeProvider(t, fake)
	out := t.TempDir()
	work := os.Getenv("KCOOK_BENCH_WORK")
	if work == "" {
		work = filepath.Join(out, "work")
	}
	var stdout, progress bytes.Buffer
	o := benchOptions{
		Suite: "masked", Agents: "direct,noop", Attempts: 1, Tasks: "masked-upper,masked-octet_length", LLM: llmFlags{Provider: "fake", BudgetUSD: 1},
		Out: out, Work: work, SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src, Validate: "full",
		Timeout: bench.DefaultTimeout, CaseTO: 10e9, Seed: 1, progressTo: &progress,
	}
	if err := runBench(context.Background(), &stdout, o); err != nil {
		t.Fatalf("%v\n%s", err, progress.String())
	}
	t.Logf("%s\n%s", stdout.String(), progress.String())
	var res bench.Results
	b, _ := os.ReadFile(filepath.Join(out, "results.json"))
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Records {
		switch r.Agent {
		case "direct":
			if !r.Verdict.Passed || r.InfraErr != "" {
				t.Errorf("reference patch for %s: %+v %s", r.TaskID, r.Verdict, r.InfraErr)
			}
		case "noop":
			if r.Verdict.Compiled || r.Verdict.Passed {
				t.Errorf("noop %s: %+v", r.TaskID, r.Verdict)
			}
		}
	}
}

type keyedFake struct {
	mu      sync.Mutex
	n       int
	quotaAt int
	good    map[string]string
}

type quotaErr struct{}

func (quotaErr) Error() string {
	return "429 RESOURCE_EXHAUSTED: GenerateRequestsPerDayPerProjectPerModel"
}
func (quotaErr) ErrorClass() llm.ErrorClass { return llm.ClassQuotaExhausted }

func (f *keyedFake) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	if f.quotaAt > 0 && n >= f.quotaAt {
		return llm.Response{}, quotaErr{}
	}
	j := llm.AttemptFrom(ctx)
	for id, diff := range f.good {
		if strings.Contains(req.Messages[0].Content, "Task "+id+" ") && j%2 == 0 {
			return llm.Response{Model: "served-x", Content: "```diff\n" + diff + "```", StopReason: llm.StopEndTurn, Usage: llm.Usage{InputTokens: 100, OutputTokens: 10}}, nil
		}
	}
	return llm.Response{Model: "served-x", Content: "no diff here", StopReason: llm.StopEndTurn, Usage: llm.Usage{InputTokens: 100, OutputTokens: 5}}, nil
}

func readResults(t *testing.T, dir string) bench.Results {
	t.Helper()
	var res bench.Results
	b, err := os.ReadFile(filepath.Join(dir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func strip(rs []bench.Record) []string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%s/%s#%d %s %s %t %d", r.Agent, r.TaskID, r.AttemptIndex, r.Class, r.Verdict.FailureKind, r.Verdict.Passed, r.Exec.Slot))
	}
	return out
}

func TestBenchQuotaStopAndResume(t *testing.T) {
	src := miniSrc(t)
	ids := []string{"masked-abs", "masked-hex", "masked-upper"}
	tasks := loadMasked(t, ids...)
	good := map[string]string{"masked-abs": reverseMask(t, src, tasks[0])}
	base := benchOptions{
		Suite: "masked", Agents: "noop,direct", Attempts: 3, Tasks: strings.Join(ids, ","), Shuffle: true,
		LLM: llmFlags{Provider: "fake", BudgetUSD: 1000, budgetSet: true}, SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src,
		Validate: "dry", Timeout: bench.DefaultTimeout, Seed: 3, CallTimeout: time.Minute, MaxRetries: 2,
		sleep: func(ctx context.Context, d time.Duration) error { return ctx.Err() },
	}

	withFakeProvider(t, &keyedFake{good: good})
	ref := base
	ref.Out, ref.progressTo = t.TempDir(), &bytes.Buffer{}
	if err := runBench(context.Background(), &bytes.Buffer{}, ref); err != nil {
		t.Fatal(err)
	}
	want := readResults(t, ref.Out)

	withFakeProvider(t, &keyedFake{good: good, quotaAt: 5})
	o := base
	o.Out, o.progressTo = t.TempDir(), &bytes.Buffer{}
	var stdout bytes.Buffer
	if err := runBench(context.Background(), &stdout, o); err != nil {
		t.Fatalf("quota stop returned an error: %v", err)
	}
	if !strings.Contains(stdout.String(), "status: stopped: quota") || !strings.Contains(stdout.String(), "kcook bench --resume "+o.Out) {
		t.Errorf("no status or resume hint:\n%s", stdout.String())
	}
	m, err := readManifest(o.Out)
	if err != nil || m.Status != bench.StatusStoppedQuota || m.Sessions != 1 {
		t.Fatalf("manifest %+v %v", m, err)
	}
	partial := readResults(t, o.Out)
	if len(partial.Records) == 0 || len(partial.Records) >= len(want.Records) || partial.Honesty == nil || partial.Honesty.Run.Status != bench.StatusStoppedQuota {
		t.Fatalf("partial results: %d records (want fewer than %d)", len(partial.Records), len(want.Records))
	}

	if err := runBench(context.Background(), &bytes.Buffer{}, o); err == nil || !strings.Contains(err.Error(), "--resume") {
		t.Errorf("second run into the same --out: %v", err)
	}
	bad := benchOptions{Resume: o.Out, LLM: llmFlags{Model: "other-model"}, changed: map[string]bool{"model": true}, progressTo: &bytes.Buffer{}}
	if err := runBench(context.Background(), &bytes.Buffer{}, bad); err == nil || !strings.Contains(err.Error(), "different condition") {
		t.Errorf("resume with another --model: %v", err)
	}
	less := benchOptions{Resume: o.Out, Attempts: 1, changed: map[string]bool{"attempts": true}, progressTo: &bytes.Buffer{}}
	if err := runBench(context.Background(), &bytes.Buffer{}, less); err == nil {
		t.Error("resume with fewer attempts accepted")
	}

	withFakeProvider(t, &keyedFake{good: good})
	r := benchOptions{Resume: o.Out, progressTo: &bytes.Buffer{}, sleep: base.sleep}
	stdout.Reset()
	if err := runBench(context.Background(), &stdout, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "status: complete") {
		t.Errorf("resume did not complete:\n%s", stdout.String())
	}
	got := readResults(t, o.Out)
	if !slices.Equal(strip(got.Records), strip(want.Records)) {
		t.Errorf("resumed records differ\n got %v\nwant %v", strip(got.Records), strip(want.Records))
	}
	for i := range got.Records {
		if got.Records[i].Attempt.Patch != want.Records[i].Attempt.Patch {
			t.Errorf("record %d: patch differs", i)
		}
	}
	m, _ = readManifest(o.Out)
	if m.Status != bench.StatusComplete || m.Sessions != 2 {
		t.Errorf("manifest after resume: %+v", m)
	}
	ledger, err := bench.ReadLedger(filepath.Join(o.Out, bench.LedgerFile))
	if err != nil || len(ledger) != len(want.Records)+1 {
		t.Errorf("ledger: %d executions (want %d final + 1 infra), %v", len(ledger), len(want.Records), err)
	}
	var st bench.StatsReport
	b, _ := os.ReadFile(filepath.Join(o.Out, "stats.json"))
	if err := json.Unmarshal(b, &st); err != nil || st.Honesty == nil {
		t.Fatalf("stats.json: %v", err)
	}
	c := st.Honesty.Conditions[0]
	if c.Condition.Provider != "fake" || c.Condition.ServedModel != "served-x" || c.Condition.RequestedModel != llm.PlaceholderModel {
		t.Errorf("condition %+v", c.Condition)
	}
	for _, a := range c.Agents {
		if a.Planned != 9 || a.Graded != 9 {
			t.Errorf("%s: planned %d graded %d", a.Agent, a.Planned, a.Graded)
		}
	}
}

func TestBenchDirectMatchedNeedsKcook(t *testing.T) {
	o := benchOptions{
		Suite: "masked", Agents: "direct,direct-matched", Attempts: 1, Out: t.TempDir(), LLM: llmFlags{Provider: "fake", BudgetUSD: 1},
		SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: t.TempDir(), Validate: "dry", progressTo: &bytes.Buffer{},
	}
	if err := runBench(context.Background(), &bytes.Buffer{}, o); err == nil || !strings.Contains(err.Error(), "add kcook") {
		t.Errorf("got %v", err)
	}
	if got, err := orderAgents([]string{"direct-matched", "direct", "kcook"}); err != nil || !slices.Equal(got, []string{"direct", "kcook", "direct-matched"}) {
		t.Errorf("order %v %v", got, err)
	}
}

func TestBenchHelpShowsFreeRun(t *testing.T) {
	root := rootCmd()
	var out bytes.Buffer
	root.SetArgs([]string{"bench", "--help"})
	root.SetOut(&out)
	root.SetErr(&out)
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"--resume", "--call-timeout", "--max-calls-per-day", "--rpm", "--shuffle",
		"--provider gemini --model gemini-3.8-flash", "--rpm 8 --max-calls-per-day 400 --out .kcook/bench/gemini-1", "direct-matched",
	} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("help lacks %q", s)
		}
	}
}

func TestBenchFreeProviderReplay(t *testing.T) {
	src := miniSrc(t)
	t.Setenv("GEMINI_API_KEY", "")
	out := t.TempDir()
	var stdout bytes.Buffer
	o := benchOptions{
		Suite: "masked", Agents: "direct", Attempts: 1, Tasks: "masked-abs", Out: out,
		LLM:       llmFlags{Provider: "gemini", Model: "gemini-3.8-flash", BudgetUSD: 1, MaxCalls: 10, Replay: t.TempDir()},
		SuitesDir: filepath.Join(repoRoot, "testdata", "bench"), Src: src, Validate: "dry", Timeout: bench.DefaultTimeout, Seed: 1,
		RPM: 8, MaxCallsPerDay: 400, CallTimeout: time.Minute, progressTo: &bytes.Buffer{},
	}
	if err := runBench(context.Background(), &stdout, o); err != nil {
		t.Fatal(err)
	}
	res := readResults(t, out)
	if len(res.Records) != 1 || res.Records[0].Class != bench.ClassModelFailure || !strings.Contains(res.Records[0].Attempt.Err, "cassette") {
		t.Fatalf("records %+v", res.Records)
	}
	h := res.Honesty
	if h == nil || h.Run.Tier != "free" || h.Run.Provider != "gemini" || h.Run.RequestedModel != "gemini-3.8-flash" || h.Run.RPM != 0 || h.Run.MaxCallsPerDay != 0 {
		t.Fatalf("run %+v", h.Run)
	}
	if !strings.Contains(strings.Join(h.Notes, " "), "$0 billed") || !strings.Contains(h.Run.ListPriceSource, "list-price") {
		t.Errorf("notes %v, list price source %q", h.Notes, h.Run.ListPriceSource)
	}
	a := h.Conditions[0].Agents[0]
	if a.BilledUSD != 0 || a.ListPriceUSD == nil || a.Graded != 1 {
		t.Errorf("agent %+v", a)
	}
}
