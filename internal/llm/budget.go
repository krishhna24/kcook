package llm

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var ErrBudgetExceeded = errors.New("llm: budget exceeded")

type BudgetExceededError struct {
	Model        string
	CapUSD       float64
	SpentUSD     float64
	ReservedUSD  float64
	ProjectedUSD float64
}

func (e *BudgetExceededError) Error() string {
	return fmt.Sprintf("llm: budget exceeded: call to %s could cost up to $%.4f; spent $%.4f + in flight $%.4f of $%.4f cap",
		e.Model, e.ProjectedUSD, e.SpentUSD, e.ReservedUSD, e.CapUSD)
}

func (e *BudgetExceededError) Unwrap() error { return ErrBudgetExceeded }

var ErrLimitExceeded = errors.New("llm: call or token limit reached")

type LimitExceededError struct {
	Limit     string
	Max       int
	Used      int
	Reserved  int
	Projected int
}

func (e *LimitExceededError) Error() string {
	return fmt.Sprintf("llm: %s limit reached: %d used + %d in flight + %d for this call > %d",
		e.Limit, e.Used, e.Reserved, e.Projected, e.Max)
}

func (e *LimitExceededError) Unwrap() []error { return []error{ErrLimitExceeded, ErrBudgetExceeded} }

var ErrNoMaxTokens = errors.New("llm: request has no MaxTokens, so its cost cannot be bounded")

type Estimator func(Request) (int, error)

func EstimateInputTokens(req Request) (int, error) {
	b, err := CanonicalRequest(req)
	if err != nil {
		return 0, err
	}
	const framing = 64
	return (len(b)+1)/2 + framing, nil
}

type Budget struct {
	inner     Client
	prices    PriceTable
	capUSD    float64
	maxCalls  int
	maxTokens int
	estimate  Estimator
	fallbacks []string

	mu             sync.Mutex
	spent          float64
	reserved       float64
	calls          int
	callsReserved  int
	tokens         int
	tokensReserved int
}

type BudgetOptions struct {
	CapUSD         float64
	Prices         PriceTable
	MaxCalls       int
	MaxTokens      int
	Estimator      Estimator
	FallbackModels []string
}

func NewBudget(inner Client, opts BudgetOptions) (*Budget, error) {
	if inner == nil {
		return nil, errors.New("llm: NewBudget needs an inner client")
	}
	if opts.CapUSD <= 0 {
		return nil, fmt.Errorf("llm: budget cap must be > 0, got %v", opts.CapUSD)
	}
	if opts.MaxCalls < 0 || opts.MaxTokens < 0 {
		return nil, fmt.Errorf("llm: MaxCalls and MaxTokens must be >= 0, got %d and %d", opts.MaxCalls, opts.MaxTokens)
	}
	for _, m := range opts.FallbackModels {
		if _, err := opts.Prices.Lookup(m); err != nil {
			return nil, fmt.Errorf("llm: fallback model: %w", err)
		}
	}
	if opts.Estimator == nil {
		opts.Estimator = EstimateInputTokens
	}
	return &Budget{
		inner: inner, prices: opts.Prices, capUSD: opts.CapUSD, maxCalls: opts.MaxCalls,
		maxTokens: opts.MaxTokens, estimate: opts.Estimator, fallbacks: opts.FallbackModels,
	}, nil
}

func (b *Budget) Calls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func (b *Budget) Tokens() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tokens
}

func (b *Budget) Limits() (maxCalls, maxTokens int) { return b.maxCalls, b.maxTokens }

func (b *Budget) Spent() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.spent
}

func (b *Budget) Remaining() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if (b.maxCalls > 0 && b.calls+b.callsReserved >= b.maxCalls) ||
		(b.maxTokens > 0 && b.tokens+b.tokensReserved >= b.maxTokens) {
		return 0
	}
	return max(0, b.capUSD-b.spent-b.reserved)
}

func (b *Budget) Projected(req Request) (float64, error) {
	usd, _, err := b.project(req)
	return usd, err
}

func (b *Budget) project(req Request) (usd float64, tokens int, err error) {
	if req.MaxTokens <= 0 {
		return 0, 0, ErrNoMaxTokens
	}
	in, err := b.estimate(req)
	if err != nil {
		return 0, 0, fmt.Errorf("llm: estimate input tokens: %w", err)
	}
	const m = 1_000_000.0
	for _, model := range append([]string{req.Model}, b.fallbacks...) {
		p, err := b.prices.Lookup(model)
		if err != nil {
			return 0, 0, err
		}
		p = p.forPrompt(in)
		usd = max(usd, float64(in)*p.maxInputRate()/m+float64(req.MaxTokens)*p.OutputPerMTok/m)
	}
	return usd, in + req.MaxTokens, nil
}

func (b *Budget) Complete(ctx context.Context, req Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, errors.Join(err, ErrNotSent)
	}
	usd, tokens, err := b.project(req)
	if err != nil {
		return Response{}, errors.Join(err, ErrNotSent)
	}
	if b.maxTokens == 0 {
		tokens = 0
	}
	if err := b.reserve(req.Model, usd, tokens); err != nil {
		return Response{}, err
	}
	resp, err := b.inner.Complete(ctx, req)
	b.settle(req, resp, err, usd, tokens)
	return resp, err
}

func (b *Budget) reserve(model string, usd float64, tokens int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.maxCalls > 0 && b.calls+b.callsReserved+1 > b.maxCalls {
		return &LimitExceededError{Limit: "calls", Max: b.maxCalls, Used: b.calls, Reserved: b.callsReserved, Projected: 1}
	}
	if b.maxTokens > 0 && b.tokens+b.tokensReserved+tokens > b.maxTokens {
		return &LimitExceededError{Limit: "tokens", Max: b.maxTokens, Used: b.tokens, Reserved: b.tokensReserved, Projected: tokens}
	}
	if b.spent+b.reserved+usd > b.capUSD {
		return &BudgetExceededError{Model: model, CapUSD: b.capUSD, SpentUSD: b.spent, ReservedUSD: b.reserved, ProjectedUSD: usd}
	}
	b.reserved += usd
	b.callsReserved++
	b.tokensReserved += tokens
	return nil
}

func (b *Budget) settle(req Request, resp Response, callErr error, usd float64, tokens int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reserved -= usd
	b.callsReserved--
	b.tokensReserved -= tokens
	switch {
	case callErr == nil || resp.Usage != (Usage{}):
		if p, err := b.prices.Lookup(ModelUsed(req, resp)); err == nil {
			b.spent += p.Cost(resp.Usage)
		} else {
			b.spent += usd
		}
		b.calls++
		b.tokens += resp.Usage.Total()
	case errors.Is(callErr, ErrNotSent):
	default:
		b.spent += usd
		b.calls++
		if !rejected(ClassOf(callErr)) {
			b.tokens += tokens
		}
	}
}

func rejected(c ErrorClass) bool {
	switch c {
	case ClassRateLimit, ClassQuotaExhausted, ClassAuth, ClassPaymentRequired, ClassModelGone, ClassBadRequest:
		return true
	}
	return false
}
