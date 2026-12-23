package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAttemptContext(t *testing.T) {
	ctx := context.Background()
	if AttemptFrom(ctx) != 0 {
		t.Fatal("default attempt must be 0")
	}
	if AttemptFrom(WithAttempt(ctx, 3)) != 3 || AttemptFrom(WithAttempt(ctx, -2)) != 0 {
		t.Fatal("WithAttempt")
	}
}

func TestCallKey(t *testing.T) {
	req := goldenRequest()
	k0, err := CallKey(Scope{}, req)
	if err != nil || k0 != goldenKey {
		t.Fatalf("zero scope must keep the v1 key: %s %v", k0, err)
	}
	seen := map[string]Scope{goldenKey: {}}
	for _, s := range []Scope{
		{Attempt: 1},
		{Attempt: 2},
		{Provider: "gemini"},
		{Provider: "gemini", Host: "a.example"},
		{Provider: "gemini", Host: "b.example"},
		{Provider: "openrouter", Host: "a.example"},
		{Provider: "gemini", Host: "a.example", Attempt: 1},
	} {
		k, err := CallKey(s, req)
		if err != nil {
			t.Fatal(err)
		}
		if prev, dup := seen[k]; dup {
			t.Fatalf("scopes %+v and %+v share key %s", prev, s, k)
		}
		seen[k] = s
	}
}

func TestCassetteAttempts(t *testing.T) {
	dir := t.TempDir()
	fake := NewFake(Reply("first", Usage{OutputTokens: 1}), Reply("second", Usage{OutputTokens: 1}))
	rec, _ := NewCassette(dir, ModeRecord, fake, CassetteOptions{})
	req := goldenRequest()
	for i := range 2 {
		if _, err := rec.Complete(WithAttempt(context.Background(), i), req); err != nil {
			t.Fatal(err)
		}
	}
	rep, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{})
	for i, want := range []string{"first", "second"} {
		r, err := rep.Complete(WithAttempt(context.Background(), i), req)
		if err != nil || r.Content != want || r.Meta.Attempt != i || !r.Meta.Replayed {
			t.Fatalf("attempt %d: %+v %v", i, r, err)
		}
	}
	k0, _ := RequestKey(req)
	k1, _ := CallKey(Scope{Attempt: 1}, req)
	for k, v := range map[string]string{k0: keyVersion, k1: scopedKeyVersion} {
		b, err := os.ReadFile(filepath.Join(dir, k+".json"))
		if err != nil || !strings.Contains(string(b), `"version": "`+v+`"`) {
			t.Fatalf("%s: %v\n%s", k, err, b)
		}
	}
}

func TestLegacyFallback(t *testing.T) {
	dir := t.TempDir()
	old, _ := NewCassette(dir, ModeRecord, NewFake(Reply("v1 answer", Usage{})), CassetteOptions{})
	req := goldenRequest()
	if _, err := old.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	legacy, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{Provider: "anthropic", BaseURL: "https://api.anthropic.com", LegacyV1: true})
	r, err := legacy.Complete(context.Background(), req)
	if err != nil || r.Content != "v1 answer" || r.Meta.Provider != "anthropic" || r.Meta.BaseHost != "api.anthropic.com" {
		t.Fatalf("fallback: %+v %v", r, err)
	}
	if _, err := legacy.Complete(WithAttempt(context.Background(), 1), req); !errors.Is(err, ErrCassetteMiss) {
		t.Fatalf("attempt 1 must not fall back: %v", err)
	}
	strict, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{Provider: "gemini", BaseURL: "https://x.example/v1"})
	if _, err := strict.Complete(context.Background(), req); !errors.Is(err, ErrCassetteMiss) || !errors.Is(err, ErrNotSent) {
		t.Fatalf("no legacy flag must not fall back: %v", err)
	}
}

func TestReplaySurfacesServedModel(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 11, 3, 23, 0, 0, 0, time.UTC)
	fake := NewFake(FakeStep{Response: Response{Model: "gemini-3.6-flash-001", Content: "x", StopReason: StopEndTurn}})
	rec, _ := NewCassette(dir, ModeRecord, fake, CassetteOptions{Provider: "gemini", BaseURL: "https://g.example/v1", Now: func() time.Time { return day }})
	req := goldenRequest()
	req.Model = "gemini-3.6-flash"
	live, err := rec.Complete(context.Background(), req)
	if err != nil || !live.Meta.ModelMismatch || live.Meta.Epoch != "2026-11-03" || live.Meta.Replayed {
		t.Fatalf("live meta = %+v %v", live.Meta, err)
	}
	rep, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{Provider: "gemini", BaseURL: "https://g.example/other/path"})
	r, err := rep.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if m := r.Meta; !m.ModelMismatch || m.ServedModel != "gemini-3.6-flash-001" || m.RequestedModel != "gemini-3.6-flash" ||
		m.Epoch != "2026-11-03" || !m.Replayed {
		t.Fatalf("replay meta = %+v", m)
	}
	b, _ := os.ReadFile(rep.Path(r.Meta.CassetteKey))
	var f cassetteFile
	if err := json.Unmarshal(b, &f); err != nil || f.Scope == nil || f.Scope.Host != "g.example" || f.Response.Meta == nil {
		t.Fatalf("file = %s", b)
	}
	if !SameModel("models/gemini-3.6-flash", "gemini-3.6-flash") || !SameModel("a/b:free", "a/b") || SameModel("a", "b") {
		t.Fatal("SameModel")
	}
}

func TestPassthroughMeta(t *testing.T) {
	pass, _ := NewCassette("", ModePassthrough, NewFake(Reply("x", Usage{})), CassetteOptions{Provider: "local", BaseURL: "http://127.0.0.1:9931/v1"})
	r, err := pass.Complete(WithAttempt(context.Background(), 4), testReq())
	if err != nil || r.Meta == nil || r.Meta.Attempt != 4 || r.Meta.BaseHost != "127.0.0.1:9931" || r.Meta.CassetteKey != "" {
		t.Fatalf("%+v %v", r.Meta, err)
	}
}

func TestObserveUsesCassetteKey(t *testing.T) {
	dir := t.TempDir()
	cas, _ := NewCassette(dir, ModeRecord, NewFake(Reply("x", Usage{})), CassetteOptions{Provider: "gemini", BaseURL: "https://g.example"})
	var got Call
	c := Observe(cas, func(c Call) { got = c })
	ctx := WithAttempt(context.Background(), 2)
	if _, err := c.Complete(ctx, testReq()); err != nil {
		t.Fatal(err)
	}
	want, _ := CallKey(Scope{Provider: "gemini", Host: "g.example", Attempt: 2}, testReq())
	if got.Key != want || got.Attempt != 2 || got.Meta == nil || got.ErrorClass != ClassNone {
		t.Fatalf("call = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, want+".json")); err != nil {
		t.Fatal("Call.Key must name the cassette file")
	}
	c2 := Observe(NewFake(), func(c Call) { got = c })
	if _, err := c2.Complete(context.Background(), testReq()); err == nil {
		t.Fatal("exhausted fake: want error")
	}
	if got.ErrorClass != ClassOther || got.Err == nil {
		t.Fatalf("failed call = %+v", got)
	}
}

type classified struct {
	c ErrorClass
	n int
}

func (e classified) Error() string          { return string(e.c) }
func (e classified) ErrorClass() ErrorClass { return e.c }
func (e classified) Retries() int           { return e.n }

func TestErrorClasses(t *testing.T) {
	wrapped := fmt.Errorf("call: %w", classified{ClassQuotaExhausted, 2})
	if ClassOf(wrapped) != ClassQuotaExhausted || RetriesOf(wrapped) != 2 {
		t.Fatal("wrapped class")
	}
	if ClassOf(nil) != ClassNone || ClassOf(context.Canceled) != ClassCanceled || ClassOf(&BudgetExceededError{}) != ClassBudget ||
		ClassOf(errors.New("x")) != ClassOther || RetriesOf(errors.New("x")) != 0 {
		t.Fatal("default classes")
	}
	if !ClassRateLimit.IsTransient() || ClassQuotaExhausted.IsTransient() {
		t.Fatal("transient/fatal")
	}
	if HostOf("https://API.example.com:8443/v1/x?y") != "api.example.com:8443" || HostOf("") != "" || HostOf("::bad") != "" {
		t.Fatal("HostOf")
	}
}

func TestBudgetCallCap(t *testing.T) {
	fake := NewFake(Reply("a", Usage{InputTokens: 10, OutputTokens: 5}), Reply("b", Usage{}), FakeStep{Err: classified{ClassRateLimit, 0}})
	b, err := NewBudget(fake, BudgetOptions{CapUSD: 1, Prices: PriceTable{"m": {}}, MaxCalls: 3, Estimator: fixedEstimate(100)})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Model: "m", MaxTokens: 10, Messages: []Message{{Role: RoleUser, Content: "x"}}}
	for i := range 3 {
		if _, err := b.Complete(context.Background(), req); (err != nil) != (i == 2) {
			t.Fatalf("call %d: err = %v", i+1, err)
		}
		if b.Calls() != i+1 {
			t.Fatalf("calls = %d after %d", b.Calls(), i+1)
		}
	}
	_, err = b.Complete(context.Background(), req)
	var le *LimitExceededError
	if !errors.As(err, &le) || le.Limit != "calls" || !errors.Is(err, ErrBudgetExceeded) || ClassOf(err) != ClassBudget {
		t.Fatalf("err = %v", err)
	}
	if b.Spent() != 0 || b.Remaining() != 0 || fake.Remaining() != 0 || b.Tokens() != 15 {
		t.Fatalf("spent %v remaining %v tokens %d", b.Spent(), b.Remaining(), b.Tokens())
	}
	if mc, mt := b.Limits(); mc != 3 || mt != 0 {
		t.Fatal("Limits")
	}
	nb, _ := NewBudget(NewFake(), BudgetOptions{CapUSD: 1, Prices: PriceTable{"m": {}}, MaxCalls: 1})
	if _, err := nb.Complete(context.Background(), req); !errors.Is(err, ErrNotSent) {
		t.Fatalf("err = %v", err)
	}
	if nb.Calls() != 0 || nb.Remaining() != 1 {
		t.Fatalf("not-sent call counted: %d", nb.Calls())
	}
}

func TestBudgetTokenCap(t *testing.T) {
	fake := NewFake(Reply("a", Usage{InputTokens: 300, OutputTokens: 100, CacheReadTokens: 50}),
		FakeStep{Err: classified{ClassQuotaExhausted, 0}}, FakeStep{Err: errors.New("timeout")})
	b, _ := NewBudget(fake, BudgetOptions{CapUSD: 1, Prices: PriceTable{"m": {}}, MaxTokens: 1000, Estimator: fixedEstimate(100)})
	req := Request{Model: "m", MaxTokens: 50, Messages: []Message{{Role: RoleUser, Content: "x"}}}
	if _, err := b.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if b.Tokens() != 450 {
		t.Fatalf("tokens = %d", b.Tokens())
	}
	if _, err := b.Complete(context.Background(), req); ClassOf(err) != ClassQuotaExhausted {
		t.Fatalf("err = %v", err)
	}
	if b.Tokens() != 450 || b.Calls() != 2 {
		t.Fatalf("tokens after rejection = %d", b.Tokens())
	}
	if _, err := b.Complete(context.Background(), req); err == nil {
		t.Fatal("timeout: want error")
	}
	if b.Tokens() != 600 {
		t.Fatalf("tokens after unknown failure = %d", b.Tokens())
	}
	tight, _ := NewBudget(NewFake(Reply("a", Usage{})), BudgetOptions{CapUSD: 1, Prices: PriceTable{"m": {}}, MaxTokens: 149, Estimator: fixedEstimate(100)})
	_, err := tight.Complete(context.Background(), req)
	var le *LimitExceededError
	if !errors.As(err, &le) || le.Limit != "tokens" || le.Projected != 150 || !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewBudget(NewFake(), BudgetOptions{CapUSD: 1, MaxCalls: -1}); err == nil {
		t.Fatal("negative cap: want error")
	}
}

func TestBudgetCallCapConcurrent(t *testing.T) {
	var mu sync.Mutex
	sent := 0
	inner := ClientFunc(func(ctx context.Context, req Request) (Response, error) {
		mu.Lock()
		sent++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return Response{}, nil
	})
	b, _ := NewBudget(inner, BudgetOptions{CapUSD: 1, Prices: PriceTable{"m": {}}, MaxCalls: 5})
	req := Request{Model: "m", MaxTokens: 1, Messages: []Message{{Role: RoleUser, Content: "x"}}}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := b.Complete(context.Background(), req); err != nil && !errors.Is(err, ErrLimitExceeded) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if sent != 5 || b.Calls() != 5 {
		t.Fatalf("sent %d calls %d, want 5", sent, b.Calls())
	}
}

func TestStackScopeFromProviderInfo(t *testing.T) {
	RegisterProviderInfo("test-scope-provider", ProviderInfo{DefaultBaseURL: "https://scope.example/v1"})
	dir := t.TempDir()
	c, err := New(Options{
		Provider: NewFake(Reply("x", Usage{})), ProviderName: "test-scope-provider", Mode: ModeRecord,
		CassetteDir: dir, CapUSD: 1, Prices: PriceTable{"m": {}}, MaxCalls: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Model: "m", MaxTokens: 1, Messages: []Message{{Role: RoleUser, Content: "x"}}}
	r, err := c.Complete(context.Background(), req)
	want, _ := CallKey(Scope{Provider: "test-scope-provider", Host: "scope.example"}, req)
	if err != nil || r.Meta.CassetteKey != want {
		t.Fatalf("key = %s, want %s (%v)", r.Meta.CassetteKey, want, err)
	}
	if _, err := c.Complete(context.Background(), req); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("MaxCalls not passed through New: %v", err)
	}
}
