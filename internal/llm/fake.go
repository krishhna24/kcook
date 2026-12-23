package llm

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

type FakeStep struct {
	Response Response
	Err      error
}

var ErrFakeExhausted = errors.New("llm: fake client has no scripted responses left")

type Fake struct {
	mu       sync.Mutex
	steps    []FakeStep
	requests []Request
}

func NewFake(steps ...FakeStep) *Fake { return &Fake{steps: steps} }

func Reply(content string, usage Usage) FakeStep {
	return FakeStep{Response: Response{Content: content, StopReason: StopEndTurn, Usage: usage}}
}

func (f *Fake) Complete(ctx context.Context, req Request) (Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if len(f.steps) == 0 {
		return Response{}, fmt.Errorf("%w (call %d): %w", ErrFakeExhausted, len(f.requests), ErrNotSent)
	}
	s := f.steps[0]
	f.steps = f.steps[1:]
	if s.Response.Model == "" && s.Err == nil {
		s.Response.Model = req.Model
	}
	return s.Response, s.Err
}

func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

func (f *Fake) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.steps)
}
