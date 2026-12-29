package agent

import (
	"context"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type Characterizer interface {
	Characterize(ctx context.Context, spec synth.Spec) (*synth.Brief, error)
}

type Plan struct {
	Units     []synth.Unit `json:"units"`
	Strategy  string       `json:"strategy"`
	Score     float64      `json:"score"`
	Rationale string       `json:"rationale"`
}

type Replan struct {
	Previous *Plan  `json:"previous"`
	Summary  string `json:"summary"`
	Round    int    `json:"round"`
}

type PlanInput struct {
	Spec   synth.Spec   `json:"spec"`
	Brief  *synth.Brief `json:"brief"`
	Replan *Replan      `json:"replan,omitempty"`
	LLM    llm.Client   `json:"-"`
	Model  string       `json:"-"`
}

type Planner interface {
	Plan(ctx context.Context, in PlanInput) (*Plan, error)
}

type ValidationInput struct {
	Workspace repo.Workspace
	Base      string
	BuildDir  string
	Changed   []string
	Cases     []validate.SQLCase
	Functions []engine.FunctionShape
}

type Validator interface {
	Validate(ctx context.Context, in ValidationInput) (validate.Report, error)
}
