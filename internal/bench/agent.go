package bench

import (
	"context"
	"time"
)

type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
}

func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

type Attempt struct {
	Patch              string        `json:"patch"`
	Tokens             Tokens        `json:"tokens"`
	CostUSD            float64       `json:"cost_usd"`
	ToolCalls          int           `json:"tool_calls"`
	RepairIterations   int           `json:"repair_iterations"`
	WallTime           time.Duration `json:"wall_time_ns"`
	HumanInterventions int           `json:"human_interventions"`
	Err                string        `json:"err,omitempty"`
	Samples            int           `json:"samples,omitempty"`
	SampleBudget       int           `json:"sample_budget,omitempty"`
	Selected           int           `json:"selected,omitempty"`
}

type Agent interface {
	Name() string
	Run(ctx context.Context, t Task) (Attempt, error)
}

type NoOp struct{}

func (NoOp) Name() string { return "noop" }

func (NoOp) Run(ctx context.Context, t Task) (Attempt, error) {
	return Attempt{}, ctx.Err()
}
