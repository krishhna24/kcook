package llm

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type overloadedErr struct{ overloaded bool }

func (e overloadedErr) Error() string          { return "busy" }
func (e overloadedErr) Overloaded() bool       { return e.overloaded }
func (e overloadedErr) ErrorClass() ErrorClass { return ClassServer }

func scripted(errs map[string]error, sent *[]string) Client {
	return ClientFunc(func(_ context.Context, req Request) (Response, error) {
		*sent = append(*sent, req.Model)
		if err := errs[req.Model]; err != nil {
			return Response{}, err
		}
		return Response{Model: req.Model, Content: "from " + req.Model, StopReason: StopEndTurn, Usage: Usage{InputTokens: 1000, OutputTokens: 1000}}, nil
	})
}

func TestFallbackWalksTheChain(t *testing.T) {
	var sent []string
	busy := overloadedErr{overloaded: true}
	c := Fallback(scripted(map[string]error{"a": busy, "b": busy}, &sent), []string{"b", "c", "d"})
	resp, err := c.Complete(context.Background(), Request{Model: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"a", "b", "c"}) || resp.Content != "from c" {
		t.Fatalf("sent %v, content %q", sent, resp.Content)
	}
	m := resp.Meta
	if m.RequestedModel != "a" || m.FallbackModel != "c" || m.ServedModel != "c" || !m.ModelMismatch {
		t.Fatalf("meta %+v", m)
	}
	if got := ModelUsed(Request{Model: "a"}, resp); got != "c" {
		t.Fatalf("ModelUsed = %s", got)
	}
}

func TestFallbackOnlyOnOverload(t *testing.T) {
	for name, err := range map[string]error{
		"not overloaded": overloadedErr{},
		"plain":          errors.New("bad request"),
	} {
		t.Run(name, func(t *testing.T) {
			var sent []string
			c := Fallback(scripted(map[string]error{"a": err}, &sent), []string{"b"})
			if _, got := c.Complete(context.Background(), Request{Model: "a"}); !errors.Is(got, err) || len(sent) != 1 {
				t.Fatalf("err %v, sent %v", got, sent)
			}
		})
	}
}

func TestFallbackExhausted(t *testing.T) {
	var sent []string
	busy := overloadedErr{overloaded: true}
	c := Fallback(scripted(map[string]error{"a": busy, "b": busy}, &sent), []string{"b"})
	_, err := c.Complete(context.Background(), Request{Model: "a"})
	if !IsOverloaded(err) || ClassOf(err) != ClassServer || len(sent) != 2 {
		t.Fatalf("err %v, sent %v", err, sent)
	}
}

func TestFallbackNotSentKeepsTheSentError(t *testing.T) {
	var sent []string
	busy := overloadedErr{overloaded: true}
	c := Fallback(scripted(map[string]error{"a": busy, "b": ErrNotSent}, &sent), []string{"b"})
	_, err := c.Complete(context.Background(), Request{Model: "a"})
	if errors.Is(err, ErrNotSent) || !IsOverloaded(err) {
		t.Fatalf("err %v: the first call was sent, so the error must not claim otherwise", err)
	}
}

func TestFallbackStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var sent []string
	c := Fallback(scripted(map[string]error{"a": overloadedErr{overloaded: true}}, &sent), []string{"b"})
	if _, err := c.Complete(ctx, Request{Model: "a"}); err == nil || len(sent) != 1 {
		t.Fatalf("err %v, sent %v", err, sent)
	}
}

func TestBudgetPricesTheFallbackChain(t *testing.T) {
	prices := PriceTable{"cheap": {InputPerMTok: 1, OutputPerMTok: 1}, "dear": {InputPerMTok: 10, OutputPerMTok: 10}}
	var sent []string
	inner := Fallback(scripted(map[string]error{"cheap": overloadedErr{overloaded: true}}, &sent), []string{"dear"})
	b, err := NewBudget(inner, BudgetOptions{CapUSD: 1, Prices: prices, Estimator: fixedEstimate(1000), FallbackModels: []string{"dear"}})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Model: "cheap", MaxTokens: 1000}
	if usd, _ := b.Projected(req); usd != 0.02 {
		t.Fatalf("projected %v: want the dearest model of the chain", usd)
	}
	if _, err := b.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if b.Spent() != 0.02 {
		t.Fatalf("spent %v: want the price of the model that served", b.Spent())
	}
	if _, err := NewBudget(inner, BudgetOptions{CapUSD: 1, Prices: prices, FallbackModels: []string{"unpriced"}}); err == nil {
		t.Fatal("an unpriced fallback model must be refused")
	}
}
