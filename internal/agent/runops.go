package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/memory"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type RetrieveInput struct {
	Query   memory.Query
	FixKind validate.Kind
}

type Retrieved struct {
	Solutions []memory.Hit
	Fixes     []synth.FixHint
}

type SynthInput struct {
	Attempt int
	Summary string
}

type RepairInput struct {
	Outcome Outcome
	Round   int
	Fixes   []synth.FixHint
}

type ops struct {
	characterize op[synth.Spec, *synth.Brief]
	retrieve     op[RetrieveInput, Retrieved]
	plan         op[PlanInput, *Plan]
	replan       op[PlanInput, *Plan]
	synthesize   op[SynthInput, *candidate]
	validate     op[*candidate, Outcome]
	repair       op[RepairInput, *candidate]
}

func (r *run) operations() ops {
	return ops{
		characterize: op[synth.Spec, *synth.Brief]{
			name: OpCharacterize,
			run: func(ctx context.Context, s synth.Spec) (*synth.Brief, error) {
				b, err := r.cfg.Characterizer.Characterize(ctx, s)
				if err == nil && b == nil {
					err = errors.New("characterizer returned no brief")
				}
				return b, err
			},
			render: func(b *synth.Brief) string {
				return fmt.Sprintf("%d siblings, %d templates, %d decls, target %s", len(b.Siblings), len(b.Templates), len(b.Decls), b.TargetFile)
			},
		},
		retrieve: op[RetrieveInput, Retrieved]{
			name: OpRetrieve,
			run:  r.retrieveMemory,
			render: func(g Retrieved) string {
				var names []string
				for _, h := range g.Solutions {
					names = append(names, h.SQLName+"("+h.Why+")")
				}
				return fmt.Sprintf("%d solution(s) %v, %d fix(es)", len(g.Solutions), names, len(g.Fixes))
			},
		},
		plan:       op[PlanInput, *Plan]{name: OpPlan, run: r.cfg.Planner.Plan, render: renderPlan},
		replan:     op[PlanInput, *Plan]{name: OpReplan, run: r.cfg.Planner.Plan, render: renderPlan},
		synthesize: op[SynthInput, *candidate]{name: OpSynthesize, run: r.synthesize, render: renderCandidate},
		validate: op[*candidate, Outcome]{
			name:   OpValidate,
			run:    r.runValidation,
			render: func(o Outcome) string { return fmt.Sprintf("passed=%v %s", o.Passed, oneLine(o.Summary, 200)) },
		},
		repair: op[RepairInput, *candidate]{name: OpRepair, run: r.repair, render: renderCandidate},
	}
}

func renderPlan(p *Plan) string {
	if p == nil {
		return "no plan"
	}
	var us []string
	for _, u := range p.Units {
		us = append(us, u.Callback+"@"+u.File)
	}
	return fmt.Sprintf("%d unit(s) %v, strategy %s", len(p.Units), us, p.Strategy)
}

func renderCandidate(c *candidate) string {
	if c.Problem != nil {
		f, _ := c.Problem.FirstFailure()
		return fmt.Sprintf("modes %v; not applied: %s", c.Modes, oneLine(f.Message, 160))
	}
	add, del := synth.DiffStats(c.Patch.Diff)
	return fmt.Sprintf("modes %v; patch +%d -%d in %v", c.Modes, add, del, c.Patch.Files)
}

func (r *run) retrieveMemory(ctx context.Context, in RetrieveInput) (Retrieved, error) {
	var out Retrieved
	if r.cfg.Memory == nil {
		return out, nil
	}
	if in.FixKind != "" {
		fx, err := r.cfg.Memory.Fixes(ctx, in.FixKind, r.job.Spec.Category, 2)
		if err != nil {
			return out, err
		}
		for _, f := range fx {
			out.Fixes = append(out.Fixes, synth.FixHint{Kind: f.Kind, Failure: f.Failure, Fix: f.Fix})
		}
		return out, nil
	}
	hits, err := r.cfg.Memory.Retrieve(ctx, in.Query)
	out.Solutions = hits
	return out, err
}

func (r *run) generate(ctx context.Context, req synth.Request) (res synth.Result, fmtErr error, err error) {
	for range 2 {
		res, err = r.syn.Generate(ctx, req)
		r.res.Modes = append(r.res.Modes, res.Mode)
		if fe, ok := errors.AsType[*synth.FormatError](err); ok {
			fmtErr = err
			req.FormatProblem = fe.Msg
			continue
		}
		return res, nil, err
	}
	return res, fmtErr, nil
}

func (r *run) place(ctx context.Context, codes map[string]synth.Code, modes []synth.Mode, anchors map[string]*synth.Sibling, problem error) (*candidate, error) {
	c := &candidate{Codes: codes, Modes: modes}
	if r.applied != nil {
		if err := synth.Revert(ctx, r.ws, r.applied); err != nil {
			return nil, fmt.Errorf("agent: revert previous candidate: %w", err)
		}
		r.applied = nil
	}
	if problem != nil {
		rep := syntheticReport(KindFormat, problem.Error())
		c.Problem = &rep
		r.cur = c
		return c, nil
	}
	var pieces []synth.Piece
	for _, u := range r.plan.Units {
		pieces = append(pieces, synth.Piece{Unit: u, Anchor: anchors[u.ID], Code: codes[u.ID]})
	}
	p, err := synth.Apply(ctx, r.ws, pieces)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rep := syntheticReport(KindApply, err.Error())
		c.Problem = &rep
		r.cur = c
		return c, nil
	}
	c.Patch, r.applied, r.cur = p, p, c
	return c, nil
}

func (r *run) anchorFor(u synth.Unit, res synth.Result) *synth.Sibling {
	if s, ok := r.brief.Sibling(u.Anchor); ok {
		return &s
	}
	return res.Anchor
}

func (r *run) synthesize(ctx context.Context, in SynthInput) (*candidate, error) {
	codes := map[string]synth.Code{}
	anchors := map[string]*synth.Sibling{}
	var modes []synth.Mode
	for _, u := range r.plan.Units {
		res, fmtErr, err := r.generate(ctx, synth.Request{
			Brief: r.brief, Unit: u, Failures: r.failures[u.ID],
			Exemplars: r.exemplars, Summary: in.Summary,
		})
		if err != nil {
			return nil, err
		}
		modes = append(modes, res.Mode)
		if fmtErr != nil {
			return r.place(ctx, codes, modes, anchors, fmt.Errorf("unit %s: %w", u.ID, fmtErr))
		}
		codes[u.ID], anchors[u.ID] = res.Code, r.anchorFor(u, res)
	}
	return r.place(ctx, codes, modes, anchors, nil)
}

func (r *run) repair(ctx context.Context, in RepairInput) (*candidate, error) {
	prev := r.cur
	codes := map[string]synth.Code{}
	anchors := map[string]*synth.Sibling{}
	if prev != nil {
		maps.Copy(codes, prev.Codes)
	}
	var modes []synth.Mode
	targets := r.plan.Units
	if prev != nil {
		targets = r.implicated(in.Outcome, prev)
		picked := map[string]bool{}
		for _, u := range targets {
			picked[u.ID] = true
		}
		for _, u := range r.plan.Units {
			if _, ok := codes[u.ID]; !ok && !picked[u.ID] {
				targets = append(targets, u)
			}
		}
	}
	for _, u := range targets {
		fb := buildFeedback(in.Outcome, r.job.Cases, r.cfg.Decls, r.brief, u)
		fb.Fixes = in.Fixes
		req := synth.Request{Brief: r.brief, Unit: u, Failures: r.failures[u.ID], Feedback: fb, Exemplars: r.exemplars}
		if c, ok := codes[u.ID]; ok {
			req.Previous = &c
		}
		res, fmtErr, err := r.generate(ctx, req)
		if err != nil {
			return nil, err
		}
		modes = append(modes, res.Mode)
		if fmtErr != nil {
			return r.place(ctx, codes, modes, anchors, fmt.Errorf("unit %s: %w", u.ID, fmtErr))
		}
		codes[u.ID] = res.Code
	}
	for _, u := range r.plan.Units {
		anchors[u.ID] = r.anchorFor(u, synth.Result{})
		if anchors[u.ID] == nil && len(r.brief.Siblings) > 0 {
			s := r.brief.Siblings[0]
			anchors[u.ID] = &s
		}
	}
	return r.place(ctx, codes, modes, anchors, nil)
}

func (r *run) runValidation(ctx context.Context, c *candidate) (Outcome, error) {
	if c.Problem != nil {
		return classify(*c.Problem, r.cfg.MaxLevel), nil
	}
	var shapes []engine.FunctionShape
	if r.cfg.Shape != nil {
		for _, u := range r.plan.Units {
			if row := c.Codes[u.ID].Registration; row != "" {
				if s, ok := r.cfg.Shape(row); ok {
					shapes = append(shapes, s)
				}
			}
		}
	}
	rep, err := r.cfg.Validator.Validate(ctx, ValidationInput{
		Workspace: r.ws, Base: r.cfg.Repo.Root, BuildDir: r.buildDir,
		Changed: c.Patch.Files, Cases: r.job.Cases, Functions: shapes,
	})
	if err != nil {
		return Outcome{}, err
	}
	if ctx.Err() != nil {
		return Outcome{}, ctx.Err()
	}
	return classify(rep, r.cfg.MaxLevel), nil
}
