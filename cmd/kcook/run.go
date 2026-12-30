package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/agent"
	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/llm/anthropic"
	"github.com/krishhna24/kcook/internal/plan"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type runOptions struct {
	Task, Repo    string
	LLM           llmFlags
	Char          charFlags
	MaxRepairs    int
	Level         string
	Planner       string
	PlanFile      string
	Work          string
	Keep          bool
	Seed          uint64
	K             int
	WallTime      time.Duration
	MaxToolCalls  int
	MaxTokens     int
	Effort        string
	progress, out io.Writer
	dbPath        string
}

func runCmd(dbPath *string) *cobra.Command {
	var o runOptions
	cmd := &cobra.Command{
		Use:   "run --task FILE [--repo DIR]",
		Short: "Synthesize one function with the full agent loop: characterize, plan, synthesize, validate, repair",
		Long: `Run copies the repository's HEAD into a private snapshot (with the task's
mask: symbols removed), indexes it, and runs one agent session on it:
characterize → retrieve memory → plan → synthesize unit by unit → validate →
repair (up to --max-repairs rounds) → re-plan or restart → remember. The
repository itself is never written to. Every step is recorded in --db, and a
report (report.md, report.html, trajectory.json) is written per session
under <dir of --db>/reports.

--plan FILE uses a plan approved with 'kcook plan' (its approved.json) for
the first attempt; re-plans use --planner.

LLM: --provider fake (the default) never sends anything: with --script FILE
it plays scripted replies, with --replay DIR it answers from cassettes,
otherwise every reply is empty. --provider gemini|openrouter|cloudflare|local uses a free tier ($0 billed) through
its OpenAI-compatible API: --model is required, the key comes from
GEMINI_API_KEY / OPENROUTER_API_KEY / CLOUDFLARE_API_TOKEN (local needs none),
and --max-calls caps the calls (default 200). --provider anthropic refuses to start
without an explicit --budget-usd; with --replay DIR it still makes no call,
otherwise it makes live, paid calls (ANTHROPIC_API_KEY).

--validate-level: L1 (syntax), L2 (+ compliance and build), L3 (+ the task's
examples through the built shell), full (L3 + the engine's test suite and
the boundary sweep).`,
		Example: `  # masked instr() with scripted replies, no API key (what make demo runs)
  kcook run --task testdata/tasks/instr.yaml --script testdata/demo/instr.run.yaml

  # a live run on Gemini's free tier ($0; set GEMINI_API_KEY first)
  kcook run --task testdata/tasks/instr.yaml --provider gemini --model gemini-3.8-flash --record .kcook/cassettes

  # replay a recorded session
  kcook run --task testdata/tasks/instr.yaml --provider anthropic --budget-usd 1 --replay .kcook/cassettes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.LLM.bind(cmd.Flags())
			o.progress, o.out, o.dbPath = cmd.ErrOrStderr(), cmd.OutOrStdout(), *dbPath
			res, err := runSession(cmd.Context(), o)
			if err != nil {
				return cassetteHint(err)
			}
			if !res.Passed {
				return fmt.Errorf("session %s did not pass: %s (see %s)", res.SessionID, res.Stop, filepath.Join(res.ReportDir, "report.md"))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Task, "task", "", "task.yaml (required)")
	f.StringVar(&o.Repo, "repo", "workspace/sqlite", "engine source tree, a git checkout (read only)")
	o.LLM.register(f, anthropic.ModelSonnet)
	o.Char.register(f)
	f.IntVar(&o.MaxRepairs, "max-repairs", agent.DefaultMaxRepairs, "repair rounds per attempt before a fresh restart (0 = none)")
	f.StringVar(&o.Level, "validate-level", "L3", "strongest validation: L1|L2|L3|full")
	f.StringVar(&o.Planner, "planner", "m3", "planner: m3 (LLM plans scored against the index; falls back to single) | single")
	f.StringVar(&o.PlanFile, "plan", "", "approved.json written by kcook plan (or a plan JSON) to use for the first attempt")
	f.StringVar(&o.Work, "work", filepath.Join(".kcook", "sessions"), "snapshots, worktrees and builds")
	f.BoolVar(&o.Keep, "keep", false, "keep the snapshot, worktree and build directory")
	f.Uint64Var(&o.Seed, "seed", 1, "seed of the template→free mode switch")
	f.IntVar(&o.K, "free-after", synth.DefaultK, "failed attempts at a unit before free mode")
	f.DurationVar(&o.WallTime, "wall-time", 30*time.Minute, "wall-time budget of the session")
	f.IntVar(&o.MaxToolCalls, "max-tool-calls", agent.DefaultMaxToolCalls, "operation budget of the session")
	f.IntVar(&o.MaxTokens, "max-tokens", synth.DefaultMaxTokens, "max tokens per code reply, thinking included (thinking models spend most of it reasoning)")
	f.StringVar(&o.Effort, "effort", "", "reasoning effort for code replies: minimal|low|medium|high (provider default when empty)")
	return cmd
}

type approvedPlan struct {
	Plan plan.Plan
	R    float64
}

func loadApproved(path string) (*approvedPlan, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var a struct {
		Plan  *plan.Plan     `json:"plan"`
		Score plan.ScoreCard `json:"score"`
	}
	if json.Unmarshal(b, &a) == nil && a.Plan != nil && len(a.Plan.Units) > 0 {
		if err := a.Plan.Validate(); err != nil {
			return nil, fmt.Errorf("--plan %s: %w", path, err)
		}
		return &approvedPlan{Plan: *a.Plan, R: a.Score.R}, nil
	}
	p, err := plan.ParseFile(b)
	if err != nil {
		return nil, fmt.Errorf("--plan %s: neither an approved.json nor a plan: %w", path, err)
	}
	return &approvedPlan{Plan: p}, nil
}

func runMask(src string, t characterize.Task) (*bench.MaskSpec, error) {
	if len(t.Mask) == 0 {
		return nil, nil
	}
	files, err := filepath.Glob(filepath.Join(src, "src", "*.c"))
	if err != nil {
		return nil, err
	}
	var where string
	for _, sym := range t.Mask {
		found := ""
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			if _, err := bench.FindFunc(b, sym); err == nil {
				found = filepath.ToSlash(strings.TrimPrefix(f, src+string(filepath.Separator)))
				break
			}
		}
		switch {
		case found == "":
			return nil, fmt.Errorf("mask: no definition of %s under %s/src", sym, src)
		case where != "" && found != where:
			return nil, fmt.Errorf("mask: %s is in %s, not %s (one file per task)", sym, found, where)
		}
		where = found
	}
	return &bench.MaskSpec{File: where, Callbacks: t.Mask, Registrations: []string{t.Name}}, nil
}

func runSession(ctx context.Context, o runOptions) (_ *agent.Result, err error) {
	if o.Task == "" {
		return nil, errors.New("--task is required (for example --task testdata/tasks/instr.yaml)")
	}
	task, err := characterize.LoadTask(o.Task)
	if err != nil {
		return nil, err
	}
	if task.Engine != "sqlite" {
		return nil, fmt.Errorf("task engine %q: only sqlite is supported", task.Engine)
	}
	if err := validatePlanner(o.Planner); err != nil {
		return nil, err
	}
	if _, err := o.Char.options(); err != nil {
		return nil, err
	}
	var approved *approvedPlan
	if o.PlanFile != "" {
		if approved, err = loadApproved(o.PlanFile); err != nil {
			return nil, err
		}
	}
	pipe, level, err := pipelineFor(o.Level, nil)
	if err != nil {
		return nil, fmt.Errorf("--validate-level: %w", err)
	}
	stack, err := o.LLM.build(o.progress)
	if err != nil {
		return nil, err
	}
	env := validate.CheckEnv(ctx)
	pipe.Env = &env
	if ok, why := env.CanRun(validate.StageSyntax); !ok {
		return nil, fmt.Errorf("cannot validate here: %s (kcook doctor lists what is missing)", why)
	}
	src, err := filepath.Abs(o.Repo)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(src, ".git")); err != nil {
		return nil, fmt.Errorf("--repo %s is not a git checkout: clone it first (git clone --depth 1 --branch version-3.55.0 https://github.com/sqlite/sqlite workspace/sqlite)", o.Repo)
	}

	id := agent.NewSessionID(time.Now())
	work, err := filepath.Abs(filepath.Join(o.Work, id))
	if err != nil {
		return nil, err
	}
	if !o.Keep {
		defer func() { _ = os.RemoveAll(work) }()
	}
	mask, err := runMask(src, task)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	r, _, err := agent.PrepareTree(ctx, src, filepath.Join(work, "tree"), mask)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(o.dbPath), 0o755); err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, o.dbPath)
	if err != nil {
		return nil, err
	}
	defer closeInto(&err, st)
	target := ""
	if mask != nil {
		target = mask.File
	}
	w := sessionWiring{
		LLM: stack, Provider: o.LLM.Provider, Store: st, Pipeline: pipe, Level: level,
		Planner: o.Planner, Approved: approved, Char: o.Char,
		Policy:    synth.ModePolicy{K: o.K, Seed: o.Seed},
		Limits:    agent.Limits{MaxRepairs: o.MaxRepairs, WallTime: o.WallTime, MaxToolCalls: o.MaxToolCalls},
		ReportDir: filepath.Join(filepath.Dir(o.dbPath), "reports"), Keep: o.Keep, Log: o.progress,
		MaxTokens: o.MaxTokens, Effort: o.Effort,
	}
	if o.MaxRepairs == 0 {
		w.Limits.MaxRepairs = -1
	}
	cfg, ix, err := w.config(ctx, r.Root, task.Request(), target)
	if err != nil {
		return nil, err
	}
	notef(o.progress, "snapshot of %s (mask %v) indexed in %s: %d symbols; ranker %s, planner %s, validation %s\n",
		src, task.Mask, time.Since(t0).Round(time.Millisecond), len(ix.Symbols), o.Char.Ranker, plannerName(o.Planner, approved), o.Level)
	wt, err := repo.NewManager(filepath.Join(work, "worktrees"))
	if err != nil {
		return nil, err
	}
	cfg.Repo, cfg.Worktrees, cfg.BuildRoot, cfg.SessionID = r, wt, filepath.Join(work, "build"), id
	res, err := agent.Run(ctx, cfg, agent.Job{Spec: agent.SpecFromTask(task), Cases: agent.CasesFromSpec(agent.SpecFromTask(task))})
	if err != nil {
		return nil, err
	}
	return res, runSummary(o.out, res, stack)
}

func plannerName(p string, approved *approvedPlan) string {
	if approved != nil {
		return "approved plan " + approved.Plan.ID() + " (re-plans: " + p + ")"
	}
	return p
}

func runSummary(w io.Writer, res *agent.Result, stack *llmStack) error {
	p := &printer{w: w}
	b := stack.Client
	p.printf("session %s: %s (%s)\n", res.SessionID, res.Status, res.Stop)
	p.printf("  plan %s, %d attempt(s), %d repair round(s), %d restart(s), %d re-plan(s), %d tool calls, %s\n",
		res.Plan.Strategy, res.Attempts, res.Repairs, res.Restarts, res.Replans, res.ToolCalls, res.Duration.Round(time.Millisecond))
	p.printf("  tokens in %d / out %d, spent $%.4f (cap remaining $%.4f)\n",
		res.Usage.InputTokens, res.Usage.OutputTokens, b.Spent(), b.Remaining())
	mem := res.Memory
	if mem == "" {
		mem = "nothing offered (the session did not pass)"
	}
	p.printf("  memory: %s\n  report: %s\n          %s\n", mem, filepath.Join(res.ReportDir, "report.md"), filepath.Join(res.ReportDir, "report.html"))
	if stack.Script != nil {
		p.printf("  (every LLM reply was scripted from %s, not generated by a model)\n", stack.Script.Path)
	}
	if res.Passed && res.Diff != "" {
		p.printf("\n%s", res.Diff)
	}
	return p.err
}
