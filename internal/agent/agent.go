package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/csrc"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/memory"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/report"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type Limits struct {
	MaxRepairs   int
	MaxRestarts  int
	MaxReplans   int
	MaxToolCalls int
	WallTime     time.Duration
}

const (
	DefaultMaxRepairs   = 3
	DefaultMaxRestarts  = 1
	DefaultMaxReplans   = 1
	DefaultMaxToolCalls = 40
)

func (l Limits) withDefaults() Limits {
	if l.MaxRepairs == 0 {
		l.MaxRepairs = DefaultMaxRepairs
	}
	if l.MaxRestarts == 0 {
		l.MaxRestarts = DefaultMaxRestarts
	}
	if l.MaxReplans == 0 {
		l.MaxReplans = DefaultMaxReplans
	}
	if l.MaxToolCalls == 0 {
		l.MaxToolCalls = DefaultMaxToolCalls
	}
	l.MaxRepairs, l.MaxRestarts, l.MaxReplans = max(0, l.MaxRepairs), max(0, l.MaxRestarts), max(0, l.MaxReplans)
	return l
}

var (
	ErrToolBudget = errors.New("agent: tool-call budget exhausted")
	ErrWallTime   = errors.New("agent: wall-time budget exhausted")
)

type Config struct {
	Store          *store.Store
	LLM            llm.Client
	Budget         *llm.Budget
	Prices         llm.PriceTable
	PriceTableDate string
	Model          string
	MaxTokens      int
	Effort         string
	Temperature    *float64
	Policy         synth.ModePolicy

	Characterizer         Characterizer
	Planner               Planner
	Validator             Validator
	Decls                 *IndexDeclarations
	Memory                *memory.Memory
	Shape                 func(row string) (engine.FunctionShape, bool)
	ExcludeSelfFromMemory bool

	Repo         repo.Repo
	Worktrees    *repo.Manager
	BuildRoot    string
	ReportDir    string
	KeepWorktree bool
	MaxLevel     validate.Level
	Limits       Limits

	SessionID string
	Log       io.Writer
	Now       func() time.Time
}

type Job struct {
	Spec  synth.Spec
	Cases []validate.SQLCase
}

type TrajectoryStep struct {
	Seq      int64         `json:"seq"`
	Op       string        `json:"op"`
	Start    time.Duration `json:"start_ns"`
	Duration time.Duration `json:"duration_ns"`
	Summary  string        `json:"summary,omitempty"`
	Error    string        `json:"error,omitempty"`
}

type Result struct {
	SessionID string              `json:"session_id"`
	Status    store.SessionStatus `json:"status"`
	Passed    bool                `json:"passed"`
	Stop      string              `json:"stop"`
	Diff      string              `json:"diff"`
	Workspace repo.Workspace      `json:"workspace"`
	ReportDir string              `json:"report_dir,omitempty"`
	Plan      *Plan               `json:"plan,omitempty"`
	Final     *Outcome            `json:"final,omitempty"`

	ToolCalls int           `json:"tool_calls"`
	Attempts  int           `json:"attempts"`
	Repairs   int           `json:"repairs"`
	Restarts  int           `json:"restarts"`
	Replans   int           `json:"replans"`
	Modes     []synth.Mode  `json:"modes"`
	Usage     llm.Usage     `json:"usage"`
	USD       float64       `json:"usd"`
	Memory    string        `json:"memory,omitempty"`
	Duration  time.Duration `json:"duration_ns"`

	Trajectory []TrajectoryStep `json:"trajectory"`
}

type candidate struct {
	Codes   map[string]synth.Code
	Patch   *synth.Patch
	Problem *validate.Report
	Modes   []synth.Mode
}

func (c *candidate) text(units []synth.Unit) string {
	var parts []string
	for _, u := range units {
		code, ok := c.Codes[u.ID]
		if !ok {
			continue
		}
		parts = append(parts, code.Text())
		if code.Registration != "" {
			parts = append(parts, code.Registration)
		}
	}
	return strings.Join(parts, "\n\n")
}

type run struct {
	cfg   *Config
	limit Limits
	job   Job
	ops   ops
	syn   *synth.Synthesizer
	now   func() time.Time
	log   *log.Logger

	id       string
	ws       repo.Workspace
	buildDir string
	started  time.Time

	mu    sync.Mutex
	curOp string
	usage llm.Usage
	usd   float64

	toolCalls int
	traj      []TrajectoryStep
	lastSeq   int64

	brief     *synth.Brief
	plan      *Plan
	exemplars []synth.Exemplar
	applied   *synth.Patch
	cur       *candidate
	failures  map[string]int
	hist      []attemptRecord
	fixes     []memory.Fix
	res       *Result
}

func (r *run) setOp(op string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.curOp
	r.curOp = op
	return prev
}

func (r *run) logf(format string, a ...any) {
	r.log.Printf("[%6.1fs] "+format, append([]any{r.now().Sub(r.started).Seconds()}, a...)...)
}

func (r *run) checkBudgets(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", ErrWallTime, err)
		}
		return err
	}
	if r.toolCalls >= r.limit.MaxToolCalls {
		return fmt.Errorf("%w: %d of %d", ErrToolBudget, r.toolCalls, r.limit.MaxToolCalls)
	}
	if b := r.cfg.Budget; b != nil && b.Remaining() <= 0 {
		return fmt.Errorf("%w: nothing left of the budget (%s)", llm.ErrBudgetExceeded, budgetLimits(b))
	}
	return nil
}

func (r *run) recordStep(ctx context.Context, op string, start time.Time, d time.Duration, err error) int64 {
	seq, serr := r.cfg.Store.AppendStep(context.WithoutCancel(ctx), store.Step{
		SessionID: r.id, Op: op, Duration: d, Error: errString(err), CreatedAt: start,
	})
	if serr != nil {
		r.logf("warning: could not record step %s: %v", op, serr)
	}
	r.lastSeq = seq
	return seq
}

func Run(ctx context.Context, cfg Config, job Job) (*Result, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	w := cfg.Log
	if w == nil {
		w = io.Discard
	}
	r := &run{cfg: &cfg, limit: cfg.Limits.withDefaults(), job: job, failures: map[string]int{}, now: cfg.Now, log: log.New(w, "", 0)}
	if r.now == nil {
		r.now = time.Now
	}
	r.started = r.now()
	r.id = cfg.SessionID
	if r.id == "" {
		r.id = NewSessionID(r.started)
	}
	r.res = &Result{SessionID: r.id}
	r.ops = r.operations()

	var err error
	if r.ws, err = cfg.Worktrees.Create(ctx, cfg.Repo, r.id); err != nil {
		return nil, fmt.Errorf("agent: worktree: %w", err)
	}
	r.res.Workspace = r.ws
	r.buildDir = filepath.Join(cfg.BuildRoot, r.id)
	if err := os.MkdirAll(r.buildDir, 0o755); err != nil {
		return nil, err
	}
	if err := cfg.Store.CreateSession(ctx, store.Session{
		ID: r.id, RepoID: cfg.Repo.ID, WorkspaceRoot: r.ws.Root,
		Branch: r.ws.Branch, BaseCommit: r.ws.Base, CreatedAt: r.started,
	}); err != nil {
		return nil, err
	}
	r.syn = &synth.Synthesizer{
		Client: llm.Observe(cfg.LLM, r.observe(ctx)), Model: cfg.Model, MaxTokens: cfg.MaxTokens, Effort: cfg.Effort,
		Temperature: cfg.Temperature, Policy: cfg.Policy,
	}
	r.logf("session %s: %s in %s", r.id, job.Spec.Name, r.ws.Root)

	lctx := ctx
	if r.limit.WallTime > 0 {
		var cancel context.CancelFunc
		lctx, cancel = context.WithTimeout(ctx, r.limit.WallTime)
		defer cancel()
	}
	stopErr := r.loop(lctx)
	return r.finish(ctx, stopErr)
}

func (c *Config) check() error {
	var missing []string
	for name, ok := range map[string]bool{
		"Store": c.Store != nil, "LLM": c.LLM != nil, "Model": c.Model != "",
		"Characterizer": c.Characterizer != nil, "Planner": c.Planner != nil, "Validator": c.Validator != nil,
		"Repo": c.Repo.Root != "", "Worktrees": c.Worktrees != nil, "BuildRoot": c.BuildRoot != "",
	} {
		if !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("agent: Config is missing %s", strings.Join(missing, ", "))
	}
	if c.MaxLevel == 0 {
		c.MaxLevel = validate.L3
	}
	return nil
}

func NewSessionID(t time.Time) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return "run-" + t.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

func (r *run) observe(ctx context.Context) func(llm.Call) {
	bg := context.WithoutCancel(ctx)
	return func(c llm.Call) {
		r.mu.Lock()
		op := r.curOp
		r.usage = r.usage.Add(c.Response.Usage)
		if c.Err == nil && r.cfg.Prices != nil {
			if p, err := r.cfg.Prices.Lookup(llm.ModelUsed(c.Request, c.Response)); err == nil {
				r.usd += p.Cost(c.Response.Usage)
			}
		}
		r.mu.Unlock()
		if errors.Is(c.Err, llm.ErrBudgetExceeded) && !errors.Is(c.Err, llm.ErrNotSent) {
			c.Err = errors.Join(c.Err, llm.ErrNotSent)
		}
		rec := r.cfg.Store.StepRecorder(bg, r.id, store.StepRecorderOptions{
			Op: "llm:" + op, Prices: r.cfg.Prices,
			OnError: func(err error) { r.logf("warning: could not record llm step: %v", err) },
		})
		rec(c)
	}
}

func (r *run) loop(ctx context.Context) error {
	brief, err := invoke(ctx, r, r.ops.characterize, r.job.Spec)
	if err != nil {
		return err
	}
	r.brief = brief
	if r.cfg.Memory != nil {
		got, err := invoke(ctx, r, r.ops.retrieve, RetrieveInput{Query: r.memoryQuery()})
		if err != nil {
			return err
		}
		for _, h := range got.Solutions {
			r.exemplars = append(r.exemplars, synth.Exemplar{SQLName: h.SQLName, Category: h.Category, Summary: h.Summary, Code: h.Code})
		}
	}
	plan, err := invoke(ctx, r, r.ops.plan, PlanInput{Spec: r.job.Spec, Brief: r.brief, LLM: r.syn.Client, Model: r.cfg.Model})
	if err != nil {
		return err
	}
	if err := r.setPlan(plan); err != nil {
		return err
	}

	for attempt := 1; ; attempt++ {
		r.res.Attempts = attempt
		summary := ""
		if attempt > 1 {
			summary = distill(r.hist)
		}
		cand, err := invoke(ctx, r, r.ops.synthesize, SynthInput{Attempt: attempt, Summary: summary})
		if err != nil {
			return err
		}
		out, err := r.validate(ctx, cand, attempt, 0)
		if err != nil {
			return err
		}
		if out.Passed {
			return nil
		}
		prev, oscillating := out, false
		for round := 1; round <= r.limit.MaxRepairs; round++ {
			r.res.Repairs++
			var fixes []synth.FixHint
			if r.cfg.Memory != nil {
				got, err := invoke(ctx, r, r.ops.retrieve, RetrieveInput{FixKind: prev.Class})
				if err != nil {
					return err
				}
				fixes = got.Fixes
			}
			before := r.cur
			cand, err = invoke(ctx, r, r.ops.repair, RepairInput{Outcome: prev, Round: round, Fixes: fixes})
			if err != nil {
				return err
			}
			out, err = r.validate(ctx, cand, attempt, round)
			if err != nil {
				return err
			}
			r.noteFix(prev, out, before, cand)
			if out.Passed {
				return nil
			}
			if out.Fingerprint == prev.Fingerprint {
				oscillating = true
				r.logf("oscillation: %s twice in a row", out.Fingerprint)
				break
			}
			prev = out
		}
		switch {
		case oscillating && r.res.Replans < r.limit.MaxReplans:
			r.res.Replans++
			plan, err := invoke(ctx, r, r.ops.replan, PlanInput{
				Spec: r.job.Spec, Brief: r.brief, LLM: r.syn.Client, Model: r.cfg.Model,
				Replan: &Replan{Previous: r.plan, Summary: distill(r.hist), Round: r.res.Replans},
			})
			if err != nil {
				return err
			}
			if err := r.setPlan(plan); err != nil {
				return err
			}
		case r.res.Restarts < r.limit.MaxRestarts:
			r.res.Restarts++
			r.logf("restart %d with a distilled failure summary", r.res.Restarts)
		default:
			return errExhausted
		}
	}
}

var errExhausted = errors.New("agent: repairs, re-plans and restarts exhausted without a passing candidate")

func (r *run) setPlan(p *Plan) error {
	if p == nil || len(p.Units) == 0 {
		return errors.New("agent: the planner returned no units")
	}
	r.plan, r.res.Plan = p, p
	r.logf("plan %s (%d unit(s), R %.3f): %s", p.Strategy, len(p.Units), p.Score, oneLine(p.Rationale, 300))
	for _, u := range p.Units {
		if _, ok := r.failures[u.ID]; !ok {
			r.failures[u.ID] = 0
		}
	}
	return nil
}

func (r *run) validate(ctx context.Context, c *candidate, attempt, round int) (Outcome, error) {
	out, err := invoke(ctx, r, r.ops.validate, c)
	if err != nil {
		return out, err
	}
	r.recordValidations(ctx, r.lastSeq, out.Report)
	r.logf("validate (attempt %d, round %d): passed=%v %s", attempt, round, out.Passed, oneLine(out.Summary, 160))
	mode := synth.ModeFree
	if len(c.Modes) > 0 {
		mode = c.Modes[len(c.Modes)-1]
	}
	r.hist = append(r.hist, attemptRecord{
		Attempt: attempt, Round: round, Mode: mode, Outcome: out,
		Rows: rowsFor(out.Report.Failures(), r.job.Cases),
	})
	if !out.Passed {
		for _, u := range r.implicated(out, c) {
			r.failures[u.ID]++
		}
	}
	r.res.Final = &out
	return out, nil
}

func (r *run) implicated(o Outcome, c *candidate) []synth.Unit {
	hit := map[string]bool{}
	for _, f := range o.Report.Failures() {
		if f.File != "" && f.Line > 0 && c.Patch != nil {
			if id, ok := c.Patch.UnitFor(f.File, f.Line); ok {
				hit[id] = true
				continue
			}
		}
		for _, u := range r.plan.Units {
			if f.Symbol != "" && (f.Symbol == u.Callback || f.Symbol == u.SQLName) {
				hit[u.ID] = true
			}
		}
	}
	var out []synth.Unit
	for _, u := range r.plan.Units {
		if hit[u.ID] {
			out = append(out, u)
		}
	}
	if len(out) == 0 {
		return r.plan.Units
	}
	return out
}

func (r *run) noteFix(prev, out Outcome, before, after *candidate) {
	if before == nil || after == nil || prev.Class == "" {
		return
	}
	for _, f := range out.Report.Failures() {
		if f.Kind == prev.Class {
			return
		}
	}
	first, _ := prev.Report.FirstFailure()
	change := lineDiff(before.text(r.plan.Units), after.text(r.plan.Units))
	if strings.TrimSpace(change) == "" {
		return
	}
	r.fixes = append(r.fixes, memory.Fix{
		Kind: prev.Class, Category: r.job.Spec.Category, SQLName: r.job.Spec.Name,
		Failure: oneLine(first.Message, 300), Change: change, SessionID: r.id,
	})
}

func (r *run) recordValidations(ctx context.Context, seq int64, rep validate.Report) {
	type failJSON struct {
		Kind    string `json:"kind"`
		File    string `json:"file,omitempty"`
		Line    int    `json:"line,omitempty"`
		Symbol  string `json:"symbol,omitempty"`
		Message string `json:"message"`
	}
	bg := context.WithoutCancel(ctx)
	for _, s := range rep.Stages {
		var fails []failJSON
		for i, f := range s.Failures {
			if i == 10 {
				break
			}
			fails = append(fails, failJSON{Kind: string(f.Kind), File: f.File, Line: f.Line, Symbol: f.Symbol, Message: oneLine(f.Message, 400)})
		}
		detail, _ := json.Marshal(map[string]any{
			"reason": s.Reason, "duration_ms": s.Duration.Milliseconds(),
			"failures": fails, "failure_count": len(s.Failures), "notes": s.Notes,
		})
		kind := ""
		if len(s.Failures) > 0 {
			kind = string(s.Failures[0].Kind)
		}
		if err := r.cfg.Store.AddValidation(bg, store.Validation{
			SessionID: r.id, Seq: seq, Stage: string(s.Stage),
			Verdict: string(s.Status), Kind: kind, Detail: detail,
		}); err != nil {
			r.logf("warning: could not record validation: %v", err)
		}
	}
}

func (r *run) finish(ctx context.Context, stopErr error) (*Result, error) {
	bg := context.WithoutCancel(ctx)
	res := r.res
	res.Passed = stopErr == nil
	switch {
	case stopErr == nil:
		res.Status, res.Stop = store.SessionSucceeded, "passed"
	case errors.Is(stopErr, llm.ErrBudgetExceeded):
		res.Status, res.Stop = store.SessionFailed, "budget: dollars: "+stopErr.Error()
	case errors.Is(stopErr, ErrToolBudget):
		res.Status, res.Stop = store.SessionFailed, "budget: tool calls: "+stopErr.Error()
	case errors.Is(stopErr, ErrWallTime) || errors.Is(stopErr, context.DeadlineExceeded):
		res.Status, res.Stop = store.SessionFailed, "budget: wall time: "+stopErr.Error()
	case errors.Is(stopErr, context.Canceled):
		res.Status, res.Stop = store.SessionAborted, "cancelled"
	case errors.Is(stopErr, errExhausted):
		res.Status, res.Stop = store.SessionFailed, "exhausted: "+stopErr.Error()
	default:
		res.Status, res.Stop = store.SessionFailed, "error: "+stopErr.Error()
	}
	r.logf("stop: %s", res.Stop)

	if diff, err := repo.Diff(bg, r.ws); err == nil {
		res.Diff = string(diff)
	} else {
		r.logf("warning: diff: %v", err)
	}
	if res.Passed && r.cfg.Memory != nil {
		res.Memory = r.remember(bg)
	}
	res.ToolCalls = r.toolCalls
	res.Trajectory = r.traj
	r.mu.Lock()
	res.Usage, res.USD = r.usage, r.usd
	r.mu.Unlock()
	res.Duration = r.now().Sub(r.started)

	if err := r.cfg.Store.EndSession(bg, r.id, res.Status, r.now()); err != nil {
		return res, err
	}
	if r.cfg.ReportDir != "" {
		dir := filepath.Join(r.cfg.ReportDir, r.id)
		if err := r.writeReport(bg, dir); err != nil {
			return res, fmt.Errorf("agent: report: %w", err)
		}
		res.ReportDir = dir
	}
	if !r.cfg.KeepWorktree {
		if err := r.cfg.Worktrees.Remove(bg, r.ws, repo.RemoveOptions{Force: true}); err != nil {
			r.logf("warning: remove worktree: %v", err)
		}
		_ = os.RemoveAll(r.buildDir)
	}
	return res, nil
}

func (r *run) remember(ctx context.Context) string {
	m := r.cfg.Memory
	rep := r.res.Final.Report
	var traj []string
	for _, t := range r.traj {
		traj = append(traj, t.Op)
	}
	ids, names := r.refsOf(r.cur.text(r.plan.Units))
	sp := r.job.Spec
	sol := memory.Solution{
		SQLName: sp.Name, Category: sp.Category, SigShape: memory.SigShape(sp.NArgs, sp.ArgTypes, sp.Returns),
		RefIDs: ids, RefNames: names, ToolCalls: r.toolCalls, Trajectory: traj, Code: r.cur.text(r.plan.Units),
		Diff: r.res.Diff, SessionID: r.id,
		Summary: fmt.Sprintf("%d attempt(s), %d repair round(s), modes %v", r.res.Attempts, r.res.Repairs, r.res.Modes),
	}
	d, err := m.Offer(ctx, sol, rep)
	msg := ""
	switch {
	case err != nil:
		msg = "solution: error: " + err.Error()
	case d.Stored:
		msg = fmt.Sprintf("solution stored (id %d): %s", d.ID, d.Reason)
	default:
		msg = "solution not stored: " + d.Reason
	}
	n, why, err := m.OfferFixes(ctx, r.fixes, rep)
	if err != nil {
		msg += "; fixes: error: " + err.Error()
	} else if len(r.fixes) > 0 {
		msg += fmt.Sprintf("; %d of %d fix(es) stored (%s)", n, len(r.fixes), why)
	}
	seq := r.recordStep(ctx, "memory", r.now(), 0, err)
	r.traj = append(r.traj, TrajectoryStep{Seq: seq, Op: "memory", Start: r.now().Sub(r.started), Summary: msg})
	r.logf("memory: %s", msg)
	return msg
}

func (r *run) refsOf(code string) (ids, names []string) {
	seen := map[string]bool{}
	for _, d := range r.brief.Decls {
		if seen[d.Name] || !identUsed(code, d.Name) {
			continue
		}
		seen[d.Name] = true
		names = append(names, d.Name)
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	return ids, names
}

func identUsed(code, name string) bool {
	for i := 0; ; {
		j := strings.Index(code[i:], name)
		if j < 0 {
			return false
		}
		s, e := i+j, i+j+len(name)
		if (s == 0 || !csrc.IsIdentByte(code[s-1])) && (e == len(code) || !csrc.IsIdentByte(code[e])) {
			return true
		}
		i = e
	}
}

func (r *run) writeReport(ctx context.Context, dir string) error {
	sess, err := r.cfg.Store.LoadSession(ctx, r.id)
	if err != nil {
		return err
	}
	if err := report.Write(dir, report.Input{Log: sess, Diff: r.res.Diff, PriceTableDate: r.cfg.PriceTableDate}); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r.res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "trajectory.json"), append(b, '\n'), 0o644)
}

func (r *run) memoryQuery() memory.Query {
	sp := r.job.Spec
	q := memory.Query{Category: sp.Category, SigShape: memory.SigShape(sp.NArgs, sp.ArgTypes, sp.Returns), K: 3}
	for i, d := range r.brief.Decls {
		if i == 30 {
			break
		}
		q.RefNames = append(q.RefNames, d.Name)
		if d.ID != "" {
			q.RefIDs = append(q.RefIDs, d.ID)
		}
	}
	if r.cfg.ExcludeSelfFromMemory {
		q.Exclude = sp.Name
	}
	return q
}

func budgetLimits(b *llm.Budget) string {
	maxCalls, maxTokens := b.Limits()
	var parts []string
	if maxCalls > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d calls used", b.Calls(), maxCalls))
	}
	if maxTokens > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d tokens used", b.Tokens(), maxTokens))
	}
	if len(parts) == 0 {
		return "dollar cap"
	}
	return strings.Join(parts, ", ") + " or the dollar cap"
}
