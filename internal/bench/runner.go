package bench

import (
	"context"
	"fmt"
	"time"
)

type Verdict struct {
	Compiled    bool         `json:"compiled"`
	Passed      bool         `json:"passed"`
	Cases       []CaseResult `json:"cases,omitempty"`
	FailureKind string       `json:"failure_kind,omitempty"`
	Detail      string       `json:"detail,omitempty"`
}

type Validator interface {
	Validate(ctx context.Context, t Task, a Attempt) (Verdict, error)
}

type ValidatorFunc func(ctx context.Context, t Task, a Attempt) (Verdict, error)

func (f ValidatorFunc) Validate(ctx context.Context, t Task, a Attempt) (Verdict, error) {
	return f(ctx, t, a)
}

type Record struct {
	Agent      string     `json:"agent"`
	TaskID     string     `json:"task_id"`
	Kind       Kind       `json:"kind"`
	Difficulty Difficulty `json:"difficulty,omitempty"`
	Category   string     `json:"category,omitempty"`
	Attempt    Attempt    `json:"attempt"`
	Verdict    Verdict    `json:"verdict"`
	InfraErr   string     `json:"infra_err,omitempty"`

	AttemptIndex int        `json:"attempt_index"`
	Class        Class      `json:"class,omitempty"`
	LLM          *CallStats `json:"llm,omitempty"`
	Exec         *Exec      `json:"exec,omitempty"`
}

type Runner struct {
	Validator Validator
	Timeout   time.Duration
	Now       func() time.Time
}

const DefaultTimeout = 300 * time.Second

func safeRun(ctx context.Context, ag Agent, t Task) (a Attempt, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("agent panic: %v", p)
		}
	}()
	return ag.Run(ctx, t)
}
