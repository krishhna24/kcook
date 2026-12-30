package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	_ "github.com/krishhna24/kcook/internal/llm/anthropic"
	"github.com/krishhna24/kcook/internal/plan"
	"github.com/krishhna24/kcook/internal/store"
)

func planCmd(dbPath *string) *cobra.Command {
	var (
		taskPath, reportPath, sessionDir, effort string
		n, maxTokens, pick                       int
		approve, edit, sequential                bool
		lf                                       llmFlags
		cf                                       charFlags
	)
	cmd := &cobra.Command{
		Use:   "plan --task FILE",
		Short: "Generate N implementation plans, score them against the index, and approve one",
		Long: `Plan characterizes the task (with the same defaults as 'kcook characterize',
or reads --report, the JSON of 'kcook characterize --json'), asks the LLM
for --n plans that each follow a different strategy, and scores every plan
against the stored index with the paper's R-score (higher is better; plans
below 0.5 are discarded). R is relative to the set, so a lone plan always
scores 1: an absolute rule therefore also rejects any plan that references
symbols the index does not have (v1 > 0) or targets a wrong file (v2 > 0),
whatever its R. The task's mask counts as absent from the index.

Everything is written to the session directory: request.json, report.json,
plans/*.json, scores.json, scores.jsonl (one line per plan, for correlating
R-scores with validation outcomes later), calls.jsonl and summary.md.

--approve approves the best kept plan (or --pick K, which may override a
rejection; what the index rejects is then removed) without asking.
--edit opens the chosen plan in $VISUAL/$EDITOR, rescores the edited plan,
shows the diff, and asks for approval (or approves it with --approve).
approved.json is what 'kcook run --plan' takes.

LLM: --provider fake (the default) never sends anything (with --script FILE
it plays scripted replies). --replay DIR answers from cassettes with any
provider and never calls the network. --provider gemini|openrouter|cloudflare|local uses a free tier ($0 billed) through
its OpenAI-compatible API: --model is required, the key comes from
GEMINI_API_KEY / OPENROUTER_API_KEY / CLOUDFLARE_API_TOKEN (local needs none),
and --max-calls caps the calls (default 200). --provider anthropic needs an explicit
--budget-usd and, without --replay, makes live, paid calls.`,
		Example: `  # scripted plan for masked instr(), approved without asking (no API key)
  kcook plan --task testdata/tasks/instr.yaml --n 1 --approve --script testdata/demo/instr.plan.yaml

  # three plans from Gemini's free tier ($0; set GEMINI_API_KEY first)
  kcook plan --task testdata/tasks/yearweek.yaml --provider gemini --model gemini-3.8-flash --record .kcook/cassettes

  # replay three recorded plans for yearweek and pick the second
  kcook plan --task testdata/tasks/yearweek.yaml --provider anthropic --budget-usd 2 --replay .kcook/cassettes --pick 2 --approve`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			lf.bind(cmd.Flags())
			if taskPath == "" {
				return errors.New("--task is required (for example --task testdata/tasks/yearweek.yaml)")
			}
			task, err := characterize.LoadTask(taskPath)
			if err != nil {
				return err
			}
			copts, err := cf.options()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			s, l, err := openIndex(ctx, *dbPath)
			if err != nil {
				return err
			}
			defer closeInto(&err, s)
			if l.Engine != task.Engine {
				return fmt.Errorf("task is for engine %q but the stored index is %q", task.Engine, l.Engine)
			}
			rep, err := loadOrCharacterize(ctx, reportPath, task.Request(), l, copts)
			if err != nil {
				return err
			}
			stack, err := lf.build(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if sessionDir == "" {
				sessionDir = filepath.Join(".kcook", "sessions", fmt.Sprintf("plan-%s-%s", task.Name, time.Now().UTC().Format("20060102T150405Z")))
			}
			model := stack.Model
			so, err := scoreOptions(l.Index.Root, task.Mask)
			if err != nil {
				return err
			}
			err = runPlan(ctx, planRun{
				Request: task.Request(), Report: rep, Index: l.Index, Regs: l.Registrations,
				Client:  stack.Client,
				Gen:     plan.Options{N: n, Model: model, MaxTokens: maxTokens, Effort: effort, Sequential: sequential || stack.Script != nil},
				Score:   so,
				Approve: approve, Edit: edit, Pick: pick, SessionDir: sessionDir,
				Out: cmd.OutOrStdout(), In: cmd.InOrStdin(), Editor: runEditor, Now: time.Now,
			})
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "spent $%.4f of $%.2f (provider %s, %s)\n", stack.Client.Spent(), lf.BudgetUSD, lf.Provider, stack.Mode)
			return errors.Join(cassetteHint(err), werr)
		},
	}
	f := cmd.Flags()
	f.StringVar(&taskPath, "task", "", "task.yaml to plan (required)")
	f.StringVar(&reportPath, "report", "", "characterization JSON written by kcook characterize --json (default: characterize now)")
	f.IntVar(&n, "n", plan.DefaultN, fmt.Sprintf("number of plans, one per strategy (at most %d)", len(plan.AllStrategies)))
	f.BoolVar(&approve, "approve", false, "approve the chosen plan without asking")
	f.BoolVar(&edit, "edit", false, "edit the chosen plan in $VISUAL/$EDITOR before approving")
	f.IntVar(&pick, "pick", 0, "choose plan K (1-based) instead of the best kept one")
	f.StringVar(&sessionDir, "session-dir", "", "where to write plans and scores (default .kcook/sessions/plan-<task>-<time>)")
	lf.register(f, plan.DefaultModel)
	cf.register(f)
	f.IntVar(&maxTokens, "max-tokens", plan.DefaultMaxTokens, "max tokens per plan (thinking + output)")
	f.StringVar(&effort, "effort", plan.DefaultEffort, `thinking effort (low, medium, high, xhigh, max; "-" = provider default)`)
	f.BoolVar(&sequential, "sequential", false, "make the plan calls one at a time (always so with --script)")
	return cmd
}

func loadOrCharacterize(ctx context.Context, path string, req characterize.Request, l *store.Loaded, opts characterize.Options) (*characterize.Report, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var rep characterize.Report
		if err := json.Unmarshal(b, &rep); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if rep.Request.Name != req.Name {
			return nil, fmt.Errorf("%s characterizes %q, not %q", path, rep.Request.Name, req.Name)
		}
		return &rep, nil
	}
	return characterize.Characterize(ctx, characterize.Input{
		Request: req, Index: l.Index, Registrations: l.Registrations,
		Source:  characterize.NewDirSource(l.Index.Root),
		Options: opts,
	})
}

func runEditor(path string) error {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		ed = "vi"
	}
	parts := strings.Fields(ed)
	c := exec.Command(parts[0], append(parts[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

type planRun struct {
	Request    characterize.Request
	Report     *characterize.Report
	Index      *index.Index
	Regs       []engine.Registration
	Client     llm.Client
	Gen        plan.Options
	Score      plan.ScoreOptions
	Approve    bool
	Edit       bool
	Pick       int
	SessionDir string
	Out        io.Writer
	In         io.Reader
	Editor     func(path string) error
	Now        func() time.Time
}

type approval struct {
	Task       string           `json:"task"`
	ApprovedAt string           `json:"approved_at"`
	Plan       plan.Plan        `json:"plan"`
	PlanID     string           `json:"plan_id"`
	Score      plan.ScoreCard   `json:"score"`
	FromPlanID string           `json:"from_plan_id"`
	Edited     bool             `json:"edited"`
	Cleaned    bool             `json:"cleaned"`
	Diff       string           `json:"diff,omitempty"`
	Weights    plan.Weights     `json:"weights"`
	Candidates []plan.ScoreCard `json:"candidates"`
}

func runPlan(ctx context.Context, r planRun) (err error) {
	out := &printer{w: r.Out}
	defer func() { err = errors.Join(err, out.err) }()
	if r.Now == nil {
		r.Now = time.Now
	}
	dir := r.SessionDir
	if err := os.MkdirAll(filepath.Join(dir, "plans"), 0o755); err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "request.json"), r.Request); err != nil {
		return err
	}
	if r.Report != nil {
		if err := writeJSONFile(filepath.Join(dir, "report.json"), r.Report); err != nil {
			return err
		}
	}

	calls, err := os.Create(filepath.Join(dir, "calls.jsonl"))
	if err != nil {
		return err
	}
	var mu sync.Mutex
	var callsErr error
	defer func() { err = errors.Join(err, callsErr, calls.Close()) }()
	gen := r.Gen
	if r.Report != nil {
		gen.Related, gen.Templates = r.Report.Related, r.Report.Templates
	}
	gen.OnCall = func(c plan.Call) {
		rec := map[string]any{"strategy": c.Strategy, "meta": c.Meta, "stop_reason": c.Response.StopReason, "usage": c.Response.Usage}
		if c.Err != nil {
			rec["error"] = c.Err.Error()
		}
		mu.Lock()
		defer mu.Unlock()
		b, _ := json.Marshal(rec)
		if _, err := calls.Write(append(b, '\n')); err != nil && callsErr == nil {
			callsErr = err
		}
	}
	var bundle characterize.ContextBundle
	if r.Report != nil {
		bundle = r.Report.Context
	}
	plans, genErr := plan.Generate(ctx, r.Client, r.Request, bundle, gen)
	if genErr != nil {
		out.printf("some plans failed:\n  %s\n", strings.ReplaceAll(genErr.Error(), "\n", "\n  "))
	}
	if len(plans) == 0 {
		return fmt.Errorf("no usable plan: %w", genErr)
	}

	scores := plan.Score(r.Index, r.Regs, plans, r.Score)
	for k, p := range plans {
		name := fmt.Sprintf("plan-%d-%s.json", k+1, p.Strategy)
		if err := os.WriteFile(filepath.Join(dir, "plans", name), p.JSON(), 0o644); err != nil {
			return err
		}
	}
	if err := writeJSONFile(filepath.Join(dir, "scores.json"), scores); err != nil {
		return err
	}
	if err := appendScoreLog(filepath.Join(dir, "scores.jsonl"), plan.LogRecords(r.Request.Name, plans, scores, r.Score, r.Now())); err != nil {
		return err
	}
	best := plan.Best(scores)
	summary := renderSummary(r.Request.Name, plans, scores, best)
	if err := os.WriteFile(filepath.Join(dir, "summary.md"), []byte(summary), 0o644); err != nil {
		return err
	}
	out.printf("%s", summary)
	out.printf("session: %s\n", dir)

	k := best
	if r.Pick != 0 {
		if r.Pick < 1 || r.Pick > len(plans) {
			return fmt.Errorf("--pick %d: there are %d plans", r.Pick, len(plans))
		}
		k = r.Pick - 1
	}
	if k < 0 {
		if rej := plan.Rejections(scores); len(rej) == len(scores) {
			out.printf("every plan was rejected by the index (v1 or v2 > 0):\n  %s\n", strings.Join(rej, "\n  "))
		}
		out.printf("no plan passed; use --pick K to choose one anyway (what the index rejects is removed first), or rerun with more plans (--n)\n")
		if r.Approve || r.Edit {
			return errors.New("no plan to approve")
		}
		return nil
	}
	if !r.Approve && !r.Edit {
		out.printf("plan %d (%s) is the best; rerun with --approve or --edit to approve it\n", k+1, plans[k].Strategy)
		return nil
	}
	generated, card := plans[k], scores[k]
	chosen := generated
	edited := false

	if r.Edit {
		path := filepath.Join(dir, "edit.json")
		if err := os.WriteFile(path, generated.JSON(), 0o644); err != nil {
			return err
		}
		if r.Editor == nil {
			return errors.New("--edit: no editor")
		}
		if err := r.Editor(path); err != nil {
			return fmt.Errorf("editor: %w", err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		p, err := plan.ParseFile(b)
		if err != nil {
			return fmt.Errorf("edited plan %s: %w", path, err)
		}
		if p.ID() != generated.ID() {
			edited = true
			if p.Meta != nil {
				m := *p.Meta
				m.Edited = true
				p.Meta = &m
			} else {
				p.Meta = &plan.Meta{Edited: true}
			}
			set := slices.Clone(plans)
			set[k] = p
			card = plan.Score(r.Index, r.Regs, set, r.Score)[k]
			out.printf("\nedited plan %d: R %.3f → %.3f (v1 %d, v2 %d, v3 %d)\n%s", k+1, scores[k].R, card.R, card.V1, card.V2, card.V3, plan.Diff(generated, p))
			if card.Rejected != "" {
				out.printf("the edited plan is still rejected: %s\n", card.Rejected)
			}
		}
		chosen = p
	}

	cleaned := false
	if len(card.Issues) > 0 {
		c := plan.Clean(chosen, card)
		if c.Validate() == nil && plan.Diff(chosen, c) != "" {
			out.printf("\nremoving what the index rejects:\n%s", plan.Diff(chosen, c))
			chosen, cleaned = c, true
			set := slices.Clone(plans)
			set[k] = c
			card = plan.Score(r.Index, r.Regs, set, r.Score)[k]
		}
		for _, is := range card.Issues {
			out.printf("remaining issue: unit %d %s %s %s\n", is.Unit, is.Kind, is.Name, is.Detail)
		}
	}

	if !r.Approve {
		out.printf("\napprove plan %d (%s, R %.3f)? [y/N] ", k+1, chosen.Strategy, card.R)
		line, _ := bufio.NewReader(r.In).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			out.printf("not approved\n")
			return nil
		}
	}
	a := approval{
		Task: r.Request.Name, ApprovedAt: r.Now().UTC().Format(time.RFC3339),
		Plan: chosen, PlanID: chosen.ID(), Score: card, FromPlanID: generated.ID(),
		Edited: edited, Cleaned: cleaned, Diff: plan.Diff(generated, chosen),
		Weights: weightsOf(r.Score), Candidates: scores,
	}
	if err := writeJSONFile(filepath.Join(dir, "approved.json"), a); err != nil {
		return err
	}
	out.printf("approved plan %d (%s) → %s\n", k+1, chosen.ID(), filepath.Join(dir, "approved.json"))
	return nil
}

func weightsOf(o plan.ScoreOptions) plan.Weights {
	if o.Weights == (plan.Weights{}) {
		return plan.DefaultWeights
	}
	return o.Weights
}

func renderSummary(task string, plans []plan.Plan, scores []plan.ScoreCard, best int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Plans for %s\n\n%s\n", task, plan.Summary(scores))
	fmt.Fprintln(&b, "R = 0.4·N(v1) + 0.4·N(v2) + 0.2·N(v3), N min-max inverted over these plans; higher is better, below 0.5 is discarded.")
	fmt.Fprintln(&b, "Absolute rule: a plan with v1 > 0 (references the index does not have) or v2 > 0 (wrong files) is rejected whatever its R.")
	for k, p := range plans {
		fmt.Fprintf(&b, "\n## %d. %s (%s)\n\n%s\n\n", k+1, p.Strategy, p.ID(), p.Summary)
		for _, u := range p.Units {
			fmt.Fprintf(&b, "- %s `%s` in %s", u.Kind, u.Symbol, u.File)
			if u.Registration != nil {
				fmt.Fprintf(&b, " — registers `%s` in %s", strings.TrimSpace(u.Registration.Line), u.Registration.Table)
			}
			fmt.Fprintln(&b)
		}
		for _, is := range scores[k].Issues {
			fmt.Fprintf(&b, "  - issue (unit %d): %s %s — %s\n", is.Unit, is.Kind, is.Name, is.Detail)
		}
		if scores[k].Rejected != "" {
			fmt.Fprintf(&b, "\n**Rejected:** %s\n", scores[k].Rejected)
		}
		if best >= 0 && k != best {
			if d := plan.Diff(plans[best], p); d != "" {
				fmt.Fprintf(&b, "\nDifference from the best plan:\n```\n%s```\n", d)
			}
		}
	}
	return b.String()
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func appendScoreLog(path string, recs []plan.LogRecord) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	for _, r := range recs {
		b, _ := json.Marshal(r)
		if _, err := f.Write(append(b, '\n')); err != nil {
			return errors.Join(err, f.Close())
		}
	}
	return f.Close()
}
