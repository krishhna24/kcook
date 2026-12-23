package llm

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestPriceCost(t *testing.T) {
	p := Price{InputPerMTok: 2, OutputPerMTok: 8, CacheReadPerMTok: 0.5}
	got := p.Cost(Usage{InputTokens: 1_000_000, OutputTokens: 500_000, CacheReadTokens: 2_000_000, CacheWriteTokens: 1_000_000})
	if got != 9 {
		t.Fatalf("cost = %v, want 9", got)
	}
	if p.maxInputRate() != 2 {
		t.Fatalf("maxInputRate = %v", p.maxInputRate())
	}
}

func TestPlaceholderPricesAreUsable(t *testing.T) {
	if _, err := PlaceholderPrices().Lookup(PlaceholderModel); err != nil {
		t.Fatal(err)
	}
}

func TestFakeScriptsInOrder(t *testing.T) {
	boom := errors.New("boom")
	f := NewFake(Reply("one", Usage{}), FakeStep{Err: boom})
	ctx := context.Background()
	r1, err := f.Complete(ctx, Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "a"}}})
	if err != nil || r1.Content != "one" || r1.Model != "m" {
		t.Fatalf("step 1: %+v %v", r1, err)
	}
	if _, err := f.Complete(ctx, Request{}); !errors.Is(err, boom) {
		t.Fatalf("step 2: %v", err)
	}
	if _, err := f.Complete(ctx, Request{}); !errors.Is(err, ErrFakeExhausted) {
		t.Fatalf("step 3: %v", err)
	}
	if reqs := f.Requests(); len(reqs) != 3 || reqs[0].Messages[0].Content != "a" || f.Remaining() != 0 {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestObserveReportsEveryCall(t *testing.T) {
	var got []Call
	c := Observe(NewFake(Reply("x", Usage{OutputTokens: 2})), func(c Call) { got = append(got, c) })
	if _, err := c.Complete(context.Background(), testReq()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), testReq()); !errors.Is(err, ErrFakeExhausted) {
		t.Fatalf("err = %v", err)
	}
	want, _ := RequestKey(testReq())
	if len(got) != 2 || got[0].Key != want || got[0].Response.Usage.OutputTokens != 2 || got[1].Err == nil {
		t.Fatalf("observed %+v", got)
	}
}

func TestStackReplay(t *testing.T) {
	c, err := New(Options{
		Mode:        ModeReplay,
		CassetteDir: filepath.Join("testdata", "cassettes"),
		CapUSD:      1,
		Prices:      PlaceholderPrices(),
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Complete(context.Background(), goldenRequest())
	if err != nil {
		t.Fatal(err)
	}
	want := PlaceholderPrices()[PlaceholderModel].Cost(resp.Usage)
	if c.Spent() != want || want == 0 {
		t.Fatalf("spent = %v, want %v", c.Spent(), want)
	}
	r := goldenRequest()
	r.Messages[0].Content = "unrecorded"
	if _, err := c.Complete(context.Background(), r); !errors.Is(err, ErrCassetteMiss) {
		t.Fatalf("err = %v", err)
	}
	if c.Spent() != want {
		t.Fatalf("miss was charged: %v", c.Spent())
	}
	if _, err := New(Options{CassetteDir: "x", CapUSD: 1}); err == nil {
		t.Fatal("missing mode: want error")
	}
}
