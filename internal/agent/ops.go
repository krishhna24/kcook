package agent

import (
	"context"
)

const (
	OpCharacterize = "characterize"
	OpRetrieve     = "retrieve-memory"
	OpPlan         = "plan"
	OpReplan       = "re-plan"
	OpSynthesize   = "synthesize"
	OpValidate     = "validate"
	OpRepair       = "repair"
)

type op[I, O any] struct {
	name   string
	run    func(ctx context.Context, in I) (O, error)
	render func(O) string
}

func invoke[I, O any](ctx context.Context, r *run, o op[I, O], in I) (O, error) {
	if err := r.checkBudgets(ctx); err != nil {
		var zero O
		return zero, err
	}
	r.toolCalls++
	prev := r.setOp(o.name)
	defer r.setOp(prev)
	start := r.now()
	out, err := o.run(ctx, in)
	dur := r.now().Sub(start)
	summary := ""
	if err == nil {
		summary = o.render(out)
	}
	seq := r.recordStep(ctx, o.name, start, dur, err)
	r.traj = append(r.traj, TrajectoryStep{Seq: seq, Op: o.name, Start: start.Sub(r.started), Duration: dur, Summary: summary, Error: errString(err)})
	return out, err
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
