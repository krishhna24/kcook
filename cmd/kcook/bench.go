package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/llm/anthropic"
	"github.com/krishhna24/kcook/internal/llm/openai"
	"github.com/krishhna24/kcook/internal/synth"
)

type benchOptions struct {
	Suite          string
	Agents         string
	Attempts       int
	Tasks          string
	Sealed         bool
	LLM            llmFlags
	KcookLevel     string
	Planner        string
	Out            string
	SuitesDir      string
	Src            string
	History        string
	Work           string
	Validate       string
	Timeout        time.Duration
	CaseTO         time.Duration
	Jobs           int
	Seed           uint64
	MaxTokens      int
	Effort         string
	Baseline       string
	KeepWork       bool
	Resume         string
	Shuffle        bool
	CallTimeout    time.Duration
	MaxCallsPerDay int
	RPM            float64
	MaxRetries     int
	progressTo     io.Writer
	changed        map[string]bool
	sleep          func(ctx context.Context, d time.Duration) error
	now            func() time.Time
}

func benchCmd() *cobra.Command {
	var o benchOptions
	cmd := &cobra.Command{
		Use:   "bench",
		Short: "Run agents over the benchmark suites (round-robin, resumable) and report Acc_EXE/Acc_RES with small-n statistics",
		Long: `Run one or more agents over the benchmark suites in testdata/bench, validate every
attempt, and write results.md/results.json and stats.md/stats.json to --out.

Agents: noop (empty patch), direct (LLM + task spec + file window), context
(direct + repository characterization), kcook (the full agent, configured
as kcook run is, validating its own candidates at --kcook-level on the
first two examples; the bench then judges its diff on every case), and
direct-matched (the direct baseline given as many samples as kcook made LLM
calls on the same task and attempt, choosing best-of-n on the two visible
example cases only; needs kcook in --agent, and always runs after it).
--agent takes a comma-separated list; the first agent is the baseline of
the paired tests.

Schedule: attempt j of every (task, agent) runs before attempt j+1 (tasks
in suite order, or shuffled per round with --shuffle and --seed), so a run
cut short still has a balanced k. Every finished attempt is appended to <out>/records.jsonl at
once; kcook bench --resume DIR continues where a run stopped, with the
options in DIR/run.json.

Failure classes: pass, model_failure, model_timeout (the agent's own wall
time or budget), infra_failure (rate limit, 5xx, network or --call-timeout,
after re-sending the identical request; not counted, re-queued for a later
round) and invalid (harness error; not graded). A daily quota (the
provider's, or --max-calls-per-day) or the dollar cap stops the run cleanly
with status "stopped: quota" and a resume hint. Pacing and backoff waits are
not charged to the agent's --timeout.

No API call is made with --provider fake (the default; --script FILE plays
scripted replies). --provider anthropic requires an explicit --budget-usd
(the cap for the whole run, across resumes), and makes live, paid calls
unless --replay DIR is given. Free providers are billed $0; reports add a
list-price estimate where one is known. --validate dry only checks that
patches apply, so its numbers measure the wiring, never the agents.`,
		Example: `  # wiring check, no API key, no build (what make bench-dry runs)
  kcook bench --agent noop,direct --attempts 1 --tasks masked-abs,masked-hex,masked-upper --validate dry --out .kcook/bench-dry

  # a free-tier run: paced to 8 requests/minute, stops cleanly at 400 requests a day
  kcook bench --suite masked --agent direct,context,kcook --attempts 5 --provider gemini --model gemini-3.8-flash \
      --rpm 8 --max-calls-per-day 400 --out .kcook/bench/gemini-1

  # the next day: continue the same run (same options, same schedule)
  kcook bench --resume .kcook/bench/gemini-1

  # is kcook's gain just more sampling? add the sample-matched direct baseline
  kcook bench --agent direct,kcook,direct-matched --attempts 5 --provider gemini --model gemini-3.8-flash --rpm 8 --out .kcook/bench/gemini-2

  # replay a recorded run of the full agent against the direct baseline
  kcook bench --agent direct,kcook --provider anthropic --budget-usd 5 --replay .kcook/cassettes --out .kcook/bench`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.LLM.bind(cmd.Flags())
			o.progressTo = cmd.ErrOrStderr()
			o.changed = map[string]bool{}
			cmd.Flags().Visit(func(f *pflag.Flag) { o.changed[f.Name] = true })
			return runBench(cmd.Context(), cmd.OutOrStdout(), o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Suite, "suite", "masked", "suite: masked|missing|contamination|all")
	f.StringVar(&o.Agents, "agent", "noop", "agents, comma-separated: noop|direct|context|kcook|direct-matched")
	f.IntVar(&o.Attempts, "attempts", 5, "attempts per (agent, task), run round-robin; the reporting protocol wants at least 5 (with --resume: may only grow)")
	f.StringVar(&o.Tasks, "tasks", "", "only these task ids, comma-separated")
	f.BoolVar(&o.Sealed, "sealed", false, "give agents a sealed tree (bench.Seal: history-free, leak-stripped); required for contamination tasks")
	o.LLM.register(f, anthropic.ModelSonnet)
	f.StringVar(&o.KcookLevel, "kcook-level", "L3", "validation level of the kcook agent's own loop: L1|L2|L3|full")
	f.StringVar(&o.Planner, "planner", "m3", "planner of the kcook agent: m3|single")
	f.StringVar(&o.Out, "out", "", "output directory (required unless --resume); must not hold another run")
	f.StringVar(&o.Resume, "resume", "", "continue the run in DIR (its run.json and records.jsonl): finished attempts are skipped")
	f.BoolVar(&o.Shuffle, "shuffle", false, "visit the tasks of each round in a shuffled order (seeded by --seed, recorded in the report)")
	f.DurationVar(&o.CallTimeout, "call-timeout", 5*time.Minute, "network timeout of one LLM request (an infra failure, retried); separate from --timeout")
	f.IntVar(&o.MaxCallsPerDay, "max-calls-per-day", 0, "stop cleanly once this many LLM requests were sent in the current UTC day, retries included (0 = no cap)")
	f.Float64Var(&o.RPM, "rpm", 0, "client-side pacing: at most this many LLM requests per minute (0 = no pacing)")
	f.IntVar(&o.MaxRetries, "max-retries", bench.DefaultMaxRetries, "identical-request retries of one LLM call after a rate limit, 5xx or network failure (-1 = none)")
	f.StringVar(&o.SuitesDir, "suites", "testdata/bench", "directory of the suite files")
	f.StringVar(&o.Src, "src", "workspace/sqlite", "pristine SQLite tree the tasks are cut from (read only)")
	f.StringVar(&o.History, "history", "workspace/sqlite-history", "full-history clone, for sealed contamination tasks (read only)")
	f.StringVar(&o.Work, "work", "", "overlays, sealed trees and builds; default <out>/work")
	f.StringVar(&o.Validate, "validate", "full", "full (apply, build, run the cases) | dry (apply only; nothing counts as compiled)")
	f.DurationVar(&o.Timeout, "timeout", bench.DefaultTimeout, "the agent's wall-time budget per attempt (pacing and retry waits excluded)")
	f.DurationVar(&o.CaseTO, "case-timeout", 10*time.Second, "time limit per test case")
	f.IntVar(&o.Jobs, "jobs", 0, "make -j for validation builds (0 = number of CPUs)")
	f.IntVar(&o.MaxTokens, "max-tokens", synth.DefaultMaxTokens, "max tokens per model reply for every agent, thinking included")
	f.StringVar(&o.Effort, "effort", "", "reasoning effort for every agent's replies: minimal|low|medium|high (provider default when empty)")
	f.Uint64Var(&o.Seed, "seed", 1, "seed of the bootstrap and permutation tests")
	f.StringVar(&o.Baseline, "baseline", "", "agent the others are compared with (default: the first --agent)")
	f.BoolVar(&o.KeepWork, "keep-work", false, "keep --work after the run")
	return cmd
}

func orderAgents(names []string) ([]string, error) {
	var out, later []string
	for _, n := range names {
		if n == "direct-matched" {
			later = append(later, n)
		} else {
			out = append(out, n)
		}
	}
	if len(later) > 0 && !slices.Contains(out, "kcook") {
		return nil, errors.New("agent direct-matched matches kcook's LLM calls: add kcook to --agent")
	}
	return append(out, later...), nil
}

func benchTier(o benchOptions, st *llmStack) string {
	switch {
	case o.LLM.Provider == "fake" && o.LLM.Script != "":
		return "scripted"
	case o.LLM.Provider == "fake":
		return "fake"
	case st.Free:
		return "free"
	}
	return "paid"
}

func listPrices(st *llmStack) (llm.PriceTable, string) {
	if st == nil || !st.Free || len(st.ListPrices) == 0 {
		return nil, ""
	}
	return st.ListPrices, openai.ListPricesNote
}

func runBench(ctx context.Context, w io.Writer, o benchOptions) (err error) {
	var manifest *benchManifest
	if o.Resume != "" {
		if o, manifest, err = resumeOptions(o); err != nil {
			return err
		}
	}
	if o.Out == "" {
		return errors.New("--out is required")
	}
	if o.Attempts < 1 {
		return fmt.Errorf("--attempts %d: must be >= 1", o.Attempts)
	}
	if o.RPM < 0 || o.MaxCallsPerDay < 0 || o.CallTimeout < 0 {
		return errors.New("--rpm, --max-calls-per-day and --call-timeout must not be negative")
	}
	agentNames := splitList(o.Agents)
	if len(agentNames) == 0 {
		return errors.New("--agent is empty")
	}
	needLLM := false
	for _, n := range agentNames {
		f, ok := agentFactories[n]
		if !ok {
			return fmt.Errorf("unknown agent %q (have %s)", n, strings.Join(slices.Sorted(maps.Keys(agentFactories)), ", "))
		}
		needLLM = needLLM || f.needsLLM
	}
	if !knownProvider(o.LLM.Provider) {
		return fmt.Errorf("unknown provider %q (have %s)", o.LLM.Provider, providerNames())
	}
	agentNames, err = orderAgents(agentNames)
	if err != nil {
		return err
	}
	if o.progressTo == nil {
		o.progressTo = io.Discard
	}

	for _, p := range []*string{&o.Out, &o.Src, &o.History, &o.Work, &o.SuitesDir} {
		if *p == "" {
			continue
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = abs
	}
	ledgerPath := filepath.Join(o.Out, bench.LedgerFile)
	var ledger []bench.Record
	if manifest == nil {
		if _, err := os.Stat(ledgerPath); err == nil {
			return fmt.Errorf("--out %s already holds a run (%s): continue it with --resume %s, or use a new --out", o.Out, bench.LedgerFile, o.Out)
		}
	} else if ledger, err = bench.ReadLedger(ledgerPath); err != nil {
		return err
	}
	var llmStackBuilt *llmStack
	spentBefore := 0.0
	for _, r := range ledger {
		spentBefore += r.Attempt.CostUSD
	}
	var budget *llm.Budget
	var transport *bench.Transport
	model, tier := o.LLM.Model, "fake"
	if needLLM || o.LLM.Provider != "fake" {
		if o.LLM.BudgetUSD <= 0 && !o.LLM.budgetSet {
			o.LLM.BudgetUSD = defaultBudgetUSD
		}
		lf := o.LLM
		if o.MaxCallsPerDay > 0 && !lf.maxCallsSet {
			lf.MaxCalls = o.MaxCallsPerDay + 1
		}
		if spentBefore > 0 && lf.BudgetUSD > 0 {
			if lf.BudgetUSD -= spentBefore; lf.BudgetUSD <= 0 {
				return fmt.Errorf("--resume: the run already spent $%.4f of its $%.2f --budget-usd; raise --budget-usd to continue", spentBefore, o.LLM.BudgetUSD)
			}
		}
		stack, err := lf.build(o.progressTo)
		if err != nil {
			return err
		}
		budget = stack.Client
		model = stack.Model
		tier = benchTier(o, stack)
		transport = &bench.Transport{
			Inner: stack.Client, CallTimeout: o.CallTimeout, MaxRetries: o.MaxRetries,
			Sleep: o.sleep, Now: o.now,
		}
		if stack.Mode != llm.ModeReplay {
			transport.RPM, transport.MaxCallsPerDay = o.RPM, o.MaxCallsPerDay
			now := time.Now
			if o.now != nil {
				now = o.now
			}
			transport.SentToday = bench.SentOn(ledger, now().UTC().Format("2006-01-02"))
		}
		llmStackBuilt = stack
		if o.LLM.PriceTableDate == "" {
			o.LLM.PriceTableDate = stack.PriceDate
		}
	}
	suites, tasks, err := selectTasks(o)
	if err != nil {
		return err
	}
	if o.Work == "" {
		o.Work = filepath.Join(o.Out, "work")
	}
	if !o.KeepWork {
		defer func() { _ = os.RemoveAll(o.Work) }()
	}
	trees := &treeSet{o: o, sealed: map[string]*bench.SealedWorkspace{}}
	if err := trees.check(tasks); err != nil {
		return err
	}

	var closers []func() error
	defer func() {
		for _, c := range closers {
			err = errors.Join(err, c())
		}
	}()
	v, err := newValidator(o, trees)
	if err != nil {
		return err
	}
	cfg := agentConfig{Opts: o, Tree: trees, onClose: &closers, Validator: v}
	if st := llmStackBuilt; st != nil {
		cfg.Stack, cfg.Client, cfg.Model, cfg.Prices = st, transport, st.Model, st.Prices
		cfg.Char = &indexCharacterizer{trees: trees, cache: map[string]*charIndex{}}
	}

	var agents []bench.Agent
	for _, n := range agentNames {
		a, err := agentFactories[n].make(cfg)
		if err != nil {
			return err
		}
		agents = append(agents, a)
	}

	if err := os.MkdirAll(o.Out, 0o755); err != nil {
		return err
	}
	now := time.Now().UTC()
	if manifest == nil {
		manifest = &benchManifest{Version: 1, Created: now}
	}
	manifest.Sessions++
	manifest.Updated, manifest.Status, manifest.Detail = now, "running", ""
	manifest.Model, manifest.Options = model, manifestOf(o)
	if err := writeManifest(o.Out, manifest); err != nil {
		return err
	}

	runner := &bench.Runner{Validator: v, Timeout: o.Timeout}
	if len(ledger) > 0 {
		notef(o.progressTo, "resuming %s: %d execution(s) on record\n", o.Out, len(ledger))
	}
	out, runErr := runner.RunSchedule(ctx, agents, tasks, bench.ScheduleOptions{
		Attempts: o.Attempts, Seed: o.Seed, Shuffle: o.Shuffle, Ledger: ledger, Progress: o.progressTo,
		Sink: func(r bench.Record) error { return bench.AppendLedger(ledgerPath, r) },
	})
	if out == nil {
		return runErr
	}

	var oracle *bench.Oracle
	var names, ids []string
	for _, s := range suites {
		if s.Oracle != nil {
			oracle = s.Oracle
		}
		names = append(names, s.Name)
	}
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}
	base := o.Baseline
	if base == "" && len(agents) > 1 {
		base = agents[0].Name()
	}
	lp, lpSrc := listPrices(llmStackBuilt)
	info := bench.RunInfo{
		Provider: o.LLM.Provider, RequestedModel: model, Tier: tier, Agents: agentNames, Tasks: ids,
		Attempts: o.Attempts, Seed: o.Seed, Shuffle: o.Shuffle, Sessions: manifest.Sessions, ListPrices: lp, ListPriceSource: lpSrc,
		RPM: o.RPM, MaxCallsPerDay: o.MaxCallsPerDay, CallTimeout: o.CallTimeout, AgentTimeout: o.Timeout,
	}
	if transport != nil && transport.MaxCallsPerDay == 0 {
		info.RPM, info.MaxCallsPerDay = 0, 0
	}
	sopts := bench.StatsOptions{Seed: o.Seed, Baseline: base, PriceTableDate: o.LLM.PriceTableDate}
	res, err := bench.NewScheduledResults(names, oracle, out, info, sopts)
	if err != nil {
		return err
	}
	if err := res.Write(o.Out); err != nil {
		return err
	}
	rep, err := res.WriteStats(o.Out, sopts)
	if err != nil {
		return err
	}
	manifest.Updated, manifest.Status, manifest.Detail = time.Now().UTC(), out.Status, out.Detail
	if err := writeManifest(o.Out, manifest); err != nil {
		return err
	}

	p := &printer{w: w}
	p.printf("%s", res.Markdown())
	p.printf("\n%d final records of %d planned (%d agents x %d tasks x %d attempts), %d executions, validator %s",
		len(out.Records), len(agents)*len(tasks)*o.Attempts, len(agents), len(tasks), o.Attempts, len(out.Executions), o.Validate)
	if budget != nil {
		p.printf(", LLM spend $%.4f of $%.2f cap by the budget meter (provider %s, %s tier)", spentBefore+budget.Spent(), o.LLM.BudgetUSD, o.LLM.Provider, tier)
	}
	if transport != nil {
		p.printf(", %d request(s) sent today (UTC)", transport.Sent())
	}
	p.printf("\nwrote %s, %s and %s (%d aggregates, %d comparisons)\n",
		filepath.Join(o.Out, "results.md"), filepath.Join(o.Out, "stats.md"), ledgerPath, len(rep.Aggregates), len(rep.Comparisons))
	p.printf("status: %s", out.Status)
	if out.Detail != "" {
		p.printf(" (%s)", out.Detail)
	}
	p.printf("\n")
	if out.Status != bench.StatusComplete {
		hint := "kcook bench --resume " + o.Out
		if out.Status == bench.StatusStoppedQuota {
			hint += "   # after the quota resets (--max-calls-per-day counts UTC days)"
		}
		p.printf("%d of %d cells are not final; resume with:\n  %s\n", len(out.Missing), len(agents)*len(tasks)*o.Attempts, hint)
	}
	return errors.Join(runErr, p.err)
}

func selectTasks(o benchOptions) ([]*bench.Suite, []bench.Task, error) {
	all, err := bench.LoadSuites(o.SuitesDir)
	if err != nil {
		return nil, nil, err
	}
	var suites []*bench.Suite
	for _, s := range all {
		if o.Suite == "all" || o.Suite == s.Name {
			suites = append(suites, s)
		}
	}
	if len(suites) == 0 {
		return nil, nil, fmt.Errorf("--suite %q: want masked, missing, contamination or all", o.Suite)
	}
	want := splitList(o.Tasks)
	var tasks []bench.Task
	found := map[string]bool{}
	for _, s := range suites {
		for _, t := range s.Tasks {
			if len(want) == 0 || slices.Contains(want, t.ID) {
				tasks = append(tasks, t)
				found[t.ID] = true
			}
		}
	}
	for _, id := range want {
		if !found[id] {
			return nil, nil, fmt.Errorf("--tasks: no task %q in suite %s", id, o.Suite)
		}
	}
	if len(tasks) == 0 {
		return nil, nil, errors.New("no tasks selected")
	}
	return suites, tasks, nil
}

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
