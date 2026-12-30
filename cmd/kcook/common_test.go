package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/krishhna24/kcook/internal/llm"
)

func TestFreeProviderFlags(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		l    llmFlags
		want string
	}{
		{"needs a model", llmFlags{Provider: "gemini", MaxCalls: 5, Replay: dir}, "needs --model"},
		{"needs a call cap", llmFlags{Provider: "local", Model: "q", Replay: dir}, "needs --max-calls"},
		{"unknown provider", llmFlags{Provider: "gpt", Model: "x", MaxCalls: 1}, "want one of fake, anthropic, cloudflare, gemini, local, openrouter"},
		{"base-url with fake", llmFlags{Provider: "fake", BudgetUSD: 1, BaseURL: "http://127.0.0.1:1"}, "--base-url"},
		{"negative cap", llmFlags{Provider: "gemini", Model: "m", MaxCalls: -1, Replay: dir}, "must not be negative"},
		{"replay without key or budget", llmFlags{Provider: "openrouter", Model: "z-ai/glm-5.3:free", MaxCalls: 3, Replay: dir}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := tc.l.build(&bytes.Buffer{})
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !st.Free || st.Client.Remaining() <= 0 {
				t.Fatalf("stack = %+v", st)
			}
			if mc, _ := st.Client.Limits(); mc != 3 {
				t.Fatalf("max calls = %d", mc)
			}
			if p, err := st.Prices.Lookup(st.Model); err != nil || p != (llm.Price{}) {
				t.Fatalf("prices = %v", st.Prices)
			}
		})
	}
	if _, err := (llmFlags{Provider: "anthropic", BudgetUSD: 1, Replay: dir}).build(&bytes.Buffer{}); err == nil {
		t.Fatal("anthropic without --budget-usd must fail")
	}
	st, err := (llmFlags{Provider: "fake", BudgetUSD: 1, MaxCalls: 200}).build(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if mc, _ := st.Client.Limits(); mc != 0 {
		t.Fatalf("fake got an implicit call cap %d", mc)
	}
}

func TestFreeProviderRecordReplay(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("authorization") != "Bearer not-a-real-key" {
			http.Error(w, "bad request "+r.URL.Path, http.StatusBadRequest)
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","model":"gemini-3.8-flash","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`))
	}))
	defer srv.Close()
	t.Setenv("GEMINI_API_KEY", "not-a-real-key")
	dir := t.TempDir()
	var warn bytes.Buffer
	rec := llmFlags{Provider: "gemini", Model: "gemini-3.8-flash", BaseURL: srv.URL + "/v1", MaxCalls: 1, Record: dir}
	st, err := rec.build(&warn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warn.String(), "LIVE calls to 127.0.0.1") || !strings.Contains(warn.String(), "at most 1 calls") {
		t.Fatalf("warning = %q", warn.String())
	}
	req := llm.Request{Model: st.Model, MaxTokens: 64, Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}
	ctx := llm.WithAttempt(context.Background(), 1)
	resp, err := st.Client.Complete(ctx, req)
	if err != nil || resp.Content != "hello" || resp.Meta.Provider != "gemini" || resp.Meta.Attempt != 1 {
		t.Fatalf("resp = %+v meta %+v err %v", resp, resp.Meta, err)
	}
	if st.Client.Spent() != 0 || st.ListPrices == nil {
		t.Fatalf("spent %v list prices %v", st.Client.Spent(), st.ListPrices)
	}
	if _, err := st.Client.Complete(ctx, req); !errors.Is(err, llm.ErrLimitExceeded) || hits.Load() != 1 {
		t.Fatalf("err = %v, hits %d", err, hits.Load())
	}
	if h := cassetteHint(llm.ErrLimitExceeded); !strings.Contains(h.Error(), "--max-calls") {
		t.Fatalf("hint = %v", h)
	}

	t.Setenv("GEMINI_API_KEY", "")
	rep := llmFlags{Provider: "gemini", Model: "gemini-3.8-flash", BaseURL: srv.URL + "/v1", MaxCalls: 5, Replay: dir}
	st2, err := rep.build(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := st2.Client.Complete(ctx, req)
	if err != nil || got.Content != "hello" || !got.Meta.Replayed || hits.Load() != 1 {
		t.Fatalf("replay = %+v err %v hits %d", got, err, hits.Load())
	}
	if _, err := st2.Client.Complete(llm.WithAttempt(context.Background(), 2), req); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("attempt 2: %v", err)
	}
}

func TestDoctorProviderKeys(t *testing.T) {
	const secret = "sk-should-never-print"
	env := map[string]string{"GEMINI_API_KEY": secret, "CLOUDFLARE_API_TOKEN": secret}
	checks := providerKeyChecks(func(k string) string { return env[k] })
	var out bytes.Buffer
	if _, err := printDoctor(&out, checks); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, secret) {
		t.Fatalf("doctor printed a key value:\n%s", s)
	}
	for _, want := range []string{
		"ANTHROPIC_API_KEY", "not set (fine: no paid calls)",
		"provider gemini", "GEMINI_API_KEY set (not shown)",
		"provider openrouter", "OPENROUTER_API_KEY not set",
		"provider cloudflare", "CLOUDFLARE_ACCOUNT_ID not set", "CLOUDFLARE_API_TOKEN set (not shown)",
		"provider local", "no key needed",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("doctor output lacks %q:\n%s", want, s)
		}
	}
	for _, c := range checks {
		if !c.OK || c.Core {
			t.Errorf("%s: provider keys are optional, never core or missing", c.Name)
		}
	}
}
