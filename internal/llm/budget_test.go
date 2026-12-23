package llm

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const testModel = "test-model"

func testPrices() PriceTable {
	return PriceTable{testModel: {InputPerMTok: 125, OutputPerMTok: 125}}
}

func fixedEstimate(n int) Estimator { return func(Request) (int, error) { return n, nil } }

func testReq() Request {
	return Request{Model: testModel, MaxTokens: 1000, Messages: []Message{{Role: RoleUser, Content: "hi"}}}
}

func newTestBudget(t *testing.T, inner Client, capUSD float64) *Budget {
	t.Helper()
	b, err := NewBudget(inner, BudgetOptions{CapUSD: capUSD, Prices: testPrices(), Estimator: fixedEstimate(1000)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBudgetRefusesBeforeSending(t *testing.T) {
	fake := NewFake(Reply("never", Usage{}))
	b := newTestBudget(t, fake, 0.20)

	_, err := b.Complete(context.Background(), testReq())
	var be *BudgetExceededError
	if !errors.As(err, &be) || !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("err = %v, want *BudgetExceededError", err)
	}
	if be.ProjectedUSD != 0.25 || be.CapUSD != 0.20 {
		t.Fatalf("error fields: %+v", be)
	}
	if n := len(fake.Requests()); n != 0 {
		t.Fatalf("inner client was called %d times", n)
	}
}

func TestBudgetChargesActualUsageAndStops(t *testing.T) {
	used := Usage{InputTokens: 1000, OutputTokens: 200}
	fake := NewFake(Reply("a", used), Reply("b", used), Reply("c", used))
	b := newTestBudget(t, fake, 0.50)

	for i := range 2 {
		if _, err := b.Complete(context.Background(), testReq()); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if got := b.Spent(); got != 0.30 {
		t.Fatalf("spent = %v, want 0.30", got)
	}
	if _, err := b.Complete(context.Background(), testReq()); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("third call err = %v, want ErrBudgetExceeded", err)
	}
	if math.Abs(b.Remaining()-0.20) > 1e-12 {
		t.Fatalf("remaining = %v", b.Remaining())
	}
	if b.Calls() != 2 {
		t.Fatalf("calls = %d", b.Calls())
	}
}

func TestBudgetRejectsUnboundedOrUnpricedCalls(t *testing.T) {
	b := newTestBudget(t, NewFake(), 10)
	r := testReq()
	r.MaxTokens = 0
	if _, err := b.Complete(context.Background(), r); !errors.Is(err, ErrNoMaxTokens) {
		t.Errorf("no max tokens: err = %v", err)
	}
	r = testReq()
	r.Model = "unpriced"
	if _, err := b.Complete(context.Background(), r); err == nil || !errors.Is(err, ErrNotSent) {
		t.Errorf("unknown model: err = %v", err)
	}
	if b.Spent() != 0 {
		t.Errorf("spent = %v", b.Spent())
	}
}

func TestBudgetChargesFailedCalls(t *testing.T) {
	boom := errors.New("timeout after send")
	partial := Usage{InputTokens: 1000}
	fake := NewFake(
		FakeStep{Err: boom},
		FakeStep{Err: boom, Response: Response{Usage: partial}},
	)
	b := newTestBudget(t, fake, 10)

	if _, err := b.Complete(context.Background(), testReq()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if b.Spent() != 0.25 {
		t.Fatalf("after unknown failure spent = %v, want 0.25", b.Spent())
	}
	if _, err := b.Complete(context.Background(), testReq()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if b.Spent() != 0.375 {
		t.Fatalf("after partial failure spent = %v, want 0.375", b.Spent())
	}
	if _, err := b.Complete(context.Background(), testReq()); !errors.Is(err, ErrFakeExhausted) {
		t.Fatalf("err = %v", err)
	}
	if b.Spent() != 0.375 {
		t.Fatalf("not-sent error was charged: spent = %v", b.Spent())
	}
}

func TestBudgetCancelledContextIsNotSent(t *testing.T) {
	fake := NewFake(Reply("x", Usage{}))
	b := newTestBudget(t, fake, 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Complete(ctx, testReq()); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(fake.Requests()) != 0 || b.Spent() != 0 {
		t.Fatal("cancelled call reached the provider or was charged")
	}
}

func TestBudgetConcurrent(t *testing.T) {
	var calls atomic.Int64
	start := make(chan struct{})
	inner := ClientFunc(func(ctx context.Context, req Request) (Response, error) {
		calls.Add(1)
		<-start
		return Response{Usage: Usage{InputTokens: 1000, OutputTokens: 1000}}, nil
	})
	b := newTestBudget(t, inner, 2.50)

	const n = 50
	var wg sync.WaitGroup
	var ok, refused atomic.Int64
	for range n {
		wg.Go(func() {
			_, err := b.Complete(context.Background(), testReq())
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrBudgetExceeded):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	for refused.Load() < n-10 {
		runtime.Gosched()
	}
	close(start)
	wg.Wait()

	if ok.Load() != 10 || calls.Load() != 10 {
		t.Fatalf("ok=%d inner calls=%d refused=%d, want 10/10/40", ok.Load(), calls.Load(), refused.Load())
	}
	if b.Spent() != 2.50 || b.Remaining() != 0 {
		t.Fatalf("spent=%v remaining=%v", b.Spent(), b.Remaining())
	}
}

func TestDefaultEstimatorIsPessimistic(t *testing.T) {
	r := testReq()
	r.Messages[0].Content = strings.Repeat("a", 3000)
	n, err := EstimateInputTokens(r)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1500 {
		t.Fatalf("estimate %d for 3000 bytes is not pessimistic", n)
	}
}

func TestNewBudgetValidates(t *testing.T) {
	if _, err := NewBudget(nil, BudgetOptions{CapUSD: 1}); err == nil {
		t.Error("nil inner: want error")
	}
	if _, err := NewBudget(NewFake(), BudgetOptions{CapUSD: 0}); err == nil {
		t.Error("zero cap: want error")
	}
}
