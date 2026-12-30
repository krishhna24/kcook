package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/krishhna24/kcook/internal/agent"
	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type agentConfig struct {
	Opts      benchOptions
	Stack     *llmStack
	Client    llm.Client
	Model     string
	Prices    llm.PriceTable
	Tree      bench.TreeView
	Char      bench.Characterizer
	Validator bench.Validator
	onClose   *[]func() error
}

var agentFactories = map[string]struct {
	needsLLM bool
	make     func(agentConfig) (bench.Agent, error)
}{
	"noop": {false, func(agentConfig) (bench.Agent, error) { return bench.NoOp{}, nil }},
	"direct": {true, func(c agentConfig) (bench.Agent, error) {
		return c.llmBaseline(bench.NewDirect(c.Client, c.Model, c.Tree)), nil
	}},
	"context": {true, func(c agentConfig) (bench.Agent, error) {
		return c.llmBaseline(bench.NewContext(c.Client, c.Model, c.Tree, c.Char)), nil
	}},
	"kcook": {true, newKcookAgent},
	"direct-matched": {true, func(c agentConfig) (bench.Agent, error) {
		d := c.llmBaseline(bench.NewDirect(c.Client, c.Model, c.Tree))
		return &bench.DirectMatched{Direct: d, Peer: "kcook", Visible: c.Validator, VisibleCases: agent.DefaultBenchExamples}, nil
	}},
}

func (c agentConfig) llmBaseline(a *bench.LLMBaseline) *bench.LLMBaseline {
	a.Prices, a.MaxTokens, a.Effort = c.Prices, c.Opts.MaxTokens, c.Opts.Effort
	return a
}

func newKcookAgent(c agentConfig) (bench.Agent, error) {
	o := c.Opts
	if err := validatePlanner(o.Planner); err != nil {
		return nil, err
	}
	if _, _, err := pipelineFor(o.KcookLevel, nil); err != nil {
		return nil, fmt.Errorf("--kcook-level: %w", err)
	}
	env := validate.CheckEnv(context.Background())
	if ok, why := env.CanRun(validate.StageSyntax); !ok {
		return nil, fmt.Errorf("agent kcook validates its own candidates and %s (kcook doctor lists what is missing)", why)
	}
	if _, err := os.Stat(filepath.Join(o.Src, ".git")); err != nil {
		return nil, fmt.Errorf("agent kcook needs --src to be a git checkout (%s is not)", o.Src)
	}
	work := filepath.Join(o.Work, "kcook")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	st, err := store.Open(context.Background(), filepath.Join(o.Out, "kcook.db"))
	if err != nil {
		return nil, err
	}
	*c.onClose = append(*c.onClose, st.Close)
	return &agent.Bench{
		Source: o.Src, History: o.History, WorkDir: work, Seal: o.Sealed, Keep: o.KeepWork,
		Configure: func(ctx context.Context, t bench.Task, tree string) (agent.Config, error) {
			pipe, level, err := pipelineFor(o.KcookLevel, &env)
			if err != nil {
				return agent.Config{}, err
			}
			w := sessionWiring{
				LLM: c.Stack, Provider: o.LLM.Provider, Store: st, Pipeline: pipe, Level: level,
				Planner: o.Planner, Char: defaultCharFlags(),
				Policy:    synth.ModePolicy{K: synth.DefaultK, Seed: o.Seed},
				Limits:    agent.Limits{},
				ReportDir: filepath.Join(o.Out, "kcook-reports"), Keep: o.KeepWork, Log: o.progressTo,
				MaxTokens: o.MaxTokens, Effort: o.Effort,
			}
			target := ""
			if t.Mask != nil {
				target = t.Mask.File
			}
			cfg, _, err := w.config(ctx, tree, charRequest(t), target)
			cfg.LLM = c.Client
			return cfg, err
		},
	}, nil
}
