package llm

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestProviderRegistry(t *testing.T) {
	calls := 0
	RegisterProvider("test-provider", func(cfg ProviderConfig) (Client, error) {
		calls++
		if cfg.BaseURL != "http://127.0.0.1:1" {
			t.Errorf("cfg = %+v", cfg)
		}
		return NewFake(Reply("live", Usage{InputTokens: 1})), nil
	})
	defer func() {
		providersMu.Lock()
		delete(providers, "test-provider")
		providersMu.Unlock()
	}()
	found := false
	for _, p := range Providers() {
		found = found || p == "test-provider"
	}
	if !found {
		t.Fatalf("Providers() = %v", Providers())
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("duplicate registration did not panic")
			}
		}()
		RegisterProvider("test-provider", func(ProviderConfig) (Client, error) { return nil, nil })
	}()

	opts := Options{
		ProviderName: "test-provider", ProviderConfig: ProviderConfig{BaseURL: "http://127.0.0.1:1"},
		Mode: ModeReplay, CassetteDir: t.TempDir(), CapUSD: 1, Prices: testPrices(),
	}
	if _, err := New(opts); err != nil || calls != 0 {
		t.Fatalf("replay: err %v, factory calls %d", err, calls)
	}
	opts.Mode = ModePassthrough
	c, err := New(opts)
	if err != nil || calls != 1 {
		t.Fatalf("passthrough: err %v, factory calls %d", err, calls)
	}
	if r, err := c.Complete(context.Background(), testReq()); err != nil || r.Content != "live" {
		t.Fatalf("%+v %v", r, err)
	}
	opts.ProviderName = "nope"
	if _, err := New(opts); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("unknown provider: %v", err)
	}
}

func TestAnthropicPrices(t *testing.T) {
	p := AnthropicPrices()
	for _, m := range []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5"} {
		if _, err := p.Lookup(m); err != nil {
			t.Fatal(err)
		}
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
	if got := p["claude-opus-5-6"].Cost(Usage{InputTokens: 1e6, OutputTokens: 1e6, CacheReadTokens: 1e6, CacheWriteTokens: 1e6}); !near(got, 29.2) {
		t.Fatalf("opus = %v", got)
	}
	h := p["claude-haiku-5-5"]
	if got := h.Cost(Usage{InputTokens: 100_000, OutputTokens: 1_000_000}); !near(got, 0.01+0.5) {
		t.Fatalf("haiku short = %v", got)
	}
	if got := h.Cost(Usage{InputTokens: 50_000, CacheReadTokens: 50_001, OutputTokens: 1_000_000}); !near(got, 50_000*0.5/1e6+50_001*0.05/1e6+2.5) {
		t.Fatalf("haiku long = %v", got)
	}
}

func TestBudgetUsesLongContextTier(t *testing.T) {
	b, err := NewBudget(NewFake(), BudgetOptions{CapUSD: 1, Prices: AnthropicPrices(), Estimator: fixedEstimate(200_000)})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Model: "claude-haiku-5-5", MaxTokens: 1000, Messages: []Message{{Role: RoleUser, Content: "x"}}}
	got, err := b.Projected(req)
	if err != nil || math.Abs(got-(0.125+0.0025)) > 1e-12 {
		t.Fatalf("projected = %v %v", got, err)
	}
	if _, err := b.Complete(context.Background(), req); !errors.Is(err, ErrFakeExhausted) {
		t.Fatalf("err = %v", err)
	}
}

func TestCanonicalProviderContent(t *testing.T) {
	m := Message{Role: RoleAssistant, Content: "c", ToolCalls: []ToolCall{{ID: "1", Name: "n"}}, ProviderContent: []byte(`[ {"type": "text", "text": "c"} ]`)}
	a := Request{Model: "m", Messages: []Message{m}}
	m.ProviderContent = []byte(`[{"text":"c","type":"text"}]`)
	b := Request{Model: "m", Messages: []Message{m}}
	ka, _ := RequestKey(a)
	kb, _ := RequestKey(b)
	if ka != kb {
		t.Fatal("whitespace/key order in provider content changes the key")
	}
	m.ProviderContent = []byte(`[{`)
	if _, err := RequestKey(Request{Messages: []Message{m}}); err == nil {
		t.Fatal("invalid provider content keyed")
	}
}
