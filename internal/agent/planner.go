package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/plan"
	"github.com/krishhna24/kcook/internal/synth"
)

type PlanAdapter struct {
	Index         *index.Index
	Registrations []engine.Registration
	Request       characterize.Request
	Report        *characterize.Report
	Characterizer *CharacterizeAdapter
	Options       plan.Options
	Score         plan.ScoreOptions
	Fallback      Planner
	Note          func(string)

	tried map[plan.StrategyID]bool
}

func (a *PlanAdapter) Plan(ctx context.Context, in PlanInput) (*Plan, error) {
	if in.LLM == nil {
		return a.fallback(ctx, in, "no LLM client")
	}
	req := a.Request
	if req.Name == "" {
		req = requestOf(in.Spec)
	}
	rep := a.Report
	if rep == nil && a.Characterizer != nil {
		rep = a.Characterizer.Last
	}
	opts := a.Options
	opts.Sequential = true
	if opts.Model == "" {
		opts.Model = in.Model
	}
	if opts.N <= 0 && len(opts.Strategies) == 0 {
		opts.N = 2
	}
	if rep != nil {
		opts.Related, opts.Templates = rep.Related, rep.Templates
	}
	var bundle characterize.ContextBundle
	if rep != nil {
		bundle = rep.Context
	}
	if a.tried == nil {
		a.tried = map[plan.StrategyID]bool{}
	}
	if in.Replan != nil {
		var fresh []plan.StrategyID
		for _, s := range plan.AllStrategies {
			if !a.tried[s.ID] {
				fresh = append(fresh, s.ID)
			}
		}
		if len(fresh) == 0 {
			return a.fallback(ctx, in, "every planning strategy was tried")
		}
		opts.Strategies, opts.N = fresh[:1], 0
		req.Description = strings.TrimSpace(req.Description + "\n\nAn earlier plan failed validation; plan differently. " + oneLine(in.Replan.Summary, 1500))
	}

	plans, genErr := plan.Generate(ctx, in.LLM, req, bundle, opts)
	for _, p := range plans {
		a.tried[p.Strategy] = true
	}
	for _, id := range opts.Strategies {
		a.tried[id] = true
	}
	if len(plans) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(genErr, llm.ErrBudgetExceeded) {
			return nil, genErr
		}
		return a.fallback(ctx, in, fmt.Sprintf("no usable plan: %v", oneLine(fmt.Sprint(genErr), 300)))
	}
	so := a.Score
	if len(so.Masked) == 0 {
		so.Masked = req.Mask
	}
	scores := plan.Score(a.Index, a.Registrations, plans, so)
	best := plan.Best(scores)
	if best < 0 {
		why := "no plan reached the R threshold: " + oneLine(plan.Summary(scores), 300)
		if rej := plan.Rejections(scores); len(rej) == len(scores) {
			why = fmt.Sprintf("all %d plan(s) rejected by the index: %s", len(scores), oneLine(strings.Join(rej, " | "), 400))
		}
		return a.fallback(ctx, in, why)
	}
	chosen := plans[best]
	if c := plan.Clean(chosen, scores[best]); c.Validate() == nil {
		chosen = c
	}
	out, err := convertPlan(chosen, in.Spec, in.Brief)
	if err != nil {
		return a.fallback(ctx, in, err.Error())
	}
	out.Score = scores[best].R
	return out, nil
}

func orSingleUnit(p Planner) Planner {
	if p == nil {
		return SingleUnitPlanner{}
	}
	return p
}

func (a *PlanAdapter) fallback(ctx context.Context, in PlanInput, why string) (*Plan, error) {
	p, err := orSingleUnit(a.Fallback).Plan(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("agent: plan (M3 unusable: %s): %w", why, err)
	}
	p.Rationale = "M3 planner unusable (" + why + "); fallback: " + p.Rationale
	if a.Note != nil {
		a.Note("plan: M3 unusable (" + why + "); falling back to the single-unit planner")
	}
	return p, nil
}

type ApprovedPlanner struct {
	Approved plan.Plan
	R        float64
	Fallback Planner
}

func (a ApprovedPlanner) Plan(ctx context.Context, in PlanInput) (*Plan, error) {
	if in.Replan != nil {
		return orSingleUnit(a.Fallback).Plan(ctx, in)
	}
	out, err := convertPlan(a.Approved, in.Spec, in.Brief)
	if err != nil {
		return nil, fmt.Errorf("agent: approved plan %s: %w", a.Approved.ID(), err)
	}
	out.Rationale = "approved plan " + a.Approved.ID() + ": " + out.Rationale
	out.Score = a.R
	return out, nil
}

func requestOf(sp synth.Spec) characterize.Request {
	return characterize.Request{
		Name: sp.Name, Engine: "sqlite", Category: characterize.Category(sp.Category),
		NArgs: sp.NArgs, Description: sp.Description, Hints: characterize.Hints{Macro: sp.Macro, Table: sp.Table},
	}
}

func convertPlan(p plan.Plan, sp synth.Spec, b *synth.Brief) (*Plan, error) {
	var helpers, callbacks []synth.Unit
	for i, u := range p.Units {
		if u.Kind == plan.KindModify {
			return nil, fmt.Errorf("plan unit %d modifies %s, which synth cannot do yet", i+1, u.Symbol)
		}
		su := synth.Unit{
			File: u.File, Callback: u.Symbol, Signature: u.Signature,
			Steps: append([]string(nil), u.Steps...), CodeElements: append([]string(nil), u.ReferencedSymbols...),
		}
		if u.Description != "" {
			su.Steps = append([]string{u.Description}, su.Steps...)
		}
		if b != nil {
			for _, s := range b.Siblings {
				if s.File == u.File {
					su.Anchor = s.Callback
					break
				}
			}
		}
		if u.Registration != nil {
			su.SQLName, su.Registration, su.Table = sp.Name, u.Registration.Line, u.Registration.Table
			callbacks = append(callbacks, su)
		} else {
			helpers = append(helpers, su)
		}
	}
	if len(callbacks) != 1 {
		return nil, fmt.Errorf("plan has %d registering units, want 1", len(callbacks))
	}
	units := slices.Concat(helpers, callbacks)
	for i := range units {
		units[i].ID = fmt.Sprintf("u%d", i+1)
		if units[i].Anchor == "" {
			return nil, fmt.Errorf("no sibling in %s to place %s next to", units[i].File, units[i].Callback)
		}
	}
	return &Plan{Units: units, Strategy: string(p.Strategy), Rationale: p.Summary}, nil
}
