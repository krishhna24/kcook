package plan

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/llm"
)

const (
	DefaultN         = 3
	DefaultModel     = "claude-opus-5-6"
	DefaultMaxTokens = 12000
	DefaultEffort    = "medium"
)

type Options struct {
	N          int
	Strategies []StrategyID
	Model      string
	MaxTokens  int
	Effort     string
	Related    []characterize.RelatedFunction
	Templates  []characterize.Template
	Sequential bool
	OnCall     func(Call)
}

type Call struct {
	Strategy StrategyID
	Request  llm.Request
	Response llm.Response
	Meta     Meta
	Err      error
}

type StrategyError struct {
	Strategy StrategyID
	Err      error
}

func (e *StrategyError) Error() string { return fmt.Sprintf("plan %s: %v", e.Strategy, e.Err) }
func (e *StrategyError) Unwrap() error { return e.Err }

var ErrUnusableReply = errors.New("unusable reply")

func Generate(ctx context.Context, client llm.Client, req characterize.Request, bundle characterize.ContextBundle, opts Options) ([]Plan, error) {
	strategies, err := pickStrategies(opts.N, opts.Strategies)
	if err != nil {
		return nil, err
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = DefaultMaxTokens
	}
	switch opts.Effort {
	case "":
		opts.Effort = DefaultEffort
	case "-":
		opts.Effort = ""
	}
	pr, err := loadPrompts(PromptVersion)
	if err != nil {
		return nil, err
	}
	data := newPromptData(req, bundle, opts)

	plans := make([]*Plan, len(strategies))
	errs := make([]error, len(strategies))
	run := func(i int) {
		p, err := generateOne(ctx, client, pr, data, strategies[i], opts)
		if err != nil {
			errs[i] = &StrategyError{Strategy: strategies[i].ID, Err: err}
			return
		}
		plans[i] = &p
	}
	if opts.Sequential {
		for i := range strategies {
			run(i)
		}
	} else {
		run(0)
		var wg sync.WaitGroup
		for i := 1; i < len(strategies); i++ {
			wg.Go(func() { run(i) })
		}
		wg.Wait()
	}

	var out []Plan
	for _, p := range plans {
		if p != nil {
			out = append(out, *p)
		}
	}
	return out, errors.Join(errs...)
}

func generateOne(ctx context.Context, client llm.Client, pr *prompts, data promptData, s Strategy, opts Options) (Plan, error) {
	data.Strategy = s
	system, user, err := pr.render(data)
	if err != nil {
		return Plan{}, err
	}
	lreq := llm.Request{
		Model:       opts.Model,
		System:      system,
		CacheSystem: true,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: user}},
		MaxTokens:   opts.MaxTokens,
		JSONSchema:  Schema,
		Effort:      opts.Effort,
	}
	key, _ := llm.RequestKey(lreq)
	meta := Meta{PromptVersion: pr.version, TemplateHash: pr.hash, PromptHash: renderedHash(system, user), Model: opts.Model, CassetteKey: key}

	resp, err := client.Complete(ctx, lreq)
	meta.StopReason, meta.Usage = resp.StopReason, resp.Usage
	if resp.Model != "" {
		meta.Model = resp.Model
	}
	if resp.Meta != nil && resp.Meta.CassetteKey != "" {
		meta.CassetteKey = resp.Meta.CassetteKey
	}
	p, perr := planFrom(resp, err, s)
	if opts.OnCall != nil {
		opts.OnCall(Call{Strategy: s.ID, Request: lreq, Response: resp, Meta: meta, Err: perr})
	}
	if perr != nil {
		return Plan{}, perr
	}
	p.Meta = &meta
	return p, nil
}

func planFrom(resp llm.Response, callErr error, s Strategy) (Plan, error) {
	if callErr != nil {
		return Plan{}, callErr
	}
	switch resp.StopReason {
	case llm.StopEndTurn, "":
	case llm.StopRefusal:
		return Plan{}, fmt.Errorf("%w: refused (category %q)", ErrUnusableReply, resp.StopDetail)
	default:
		return Plan{}, fmt.Errorf("%w: stop reason %q", ErrUnusableReply, resp.StopReason)
	}
	p, err := Parse([]byte(resp.Content))
	if err != nil {
		return Plan{}, fmt.Errorf("%w: %w", ErrUnusableReply, err)
	}
	if p.Strategy != s.ID {
		return Plan{}, fmt.Errorf("%w: asked for strategy %q, got %q", ErrUnusableReply, s.ID, p.Strategy)
	}
	return p, nil
}
