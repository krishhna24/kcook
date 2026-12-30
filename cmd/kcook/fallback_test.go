package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/pflag"

	"github.com/krishhna24/kcook/internal/llm"
)

func TestFallbackModelFlagRepeats(t *testing.T) {
	var l llmFlags
	f := pflag.NewFlagSet("x", pflag.ContinueOnError)
	l.register(f, "")
	if err := f.Parse([]string{"--fallback-model", "b", "--fallback-model", "c"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.Fallback, []string{"b", "c"}) {
		t.Fatalf("fallbacks %v", l.Fallback)
	}
}

func TestFallbackModelValidation(t *testing.T) {
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		l    llmFlags
		want string
	}{
		"fake provider":      {llmFlags{Provider: "fake", BudgetUSD: 1, Fallback: []string{"b"}}, "needs a network provider"},
		"same as model":      {llmFlags{Provider: "gemini", Model: "a", MaxCalls: 1, Replay: dir, Fallback: []string{"a"}}, "other than --model"},
		"repeated":           {llmFlags{Provider: "gemini", Model: "a", MaxCalls: 1, Replay: dir, Fallback: []string{"b", "b"}}, "earlier fallbacks"},
		"unpriced anthropic": {llmFlags{Provider: "anthropic", BudgetUSD: 1, budgetSet: true, Replay: dir, Fallback: []string{"claude-x"}}, "--fallback-model \"claude-x\" has no price"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := tc.l.build(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFallbackModelServesOverloadedCalls(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		sent = append(sent, body.Model)
		mu.Unlock()
		w.Header().Set("content-type", "application/json")
		if body.Model == "busy" {
			w.Header().Set("retry-after", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":503,"message":"This model is currently experiencing high demand.","status":"UNAVAILABLE"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"model":"`+body.Model+`","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer srv.Close()

	l := llmFlags{Provider: "local", Model: "busy", BaseURL: srv.URL, MaxCalls: 2, Record: t.TempDir(), Fallback: []string{"spare"}}
	st, err := l.build(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := st.Client.Complete(context.Background(), llm.Request{
		Model: st.Model, MaxTokens: 8, Messages: []llm.Message{{Role: llm.RoleUser, Content: "x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m := resp.Meta; m.RequestedModel != "busy" || m.ServedModel != "spare" || !m.ModelMismatch {
		t.Fatalf("meta %+v", m)
	}
	if want := []string{"busy", "busy", "busy", "spare"}; !slices.Equal(sent, want) || st.Client.Calls() != 1 {
		t.Fatalf("sent %v (%d budget calls)", sent, st.Client.Calls())
	}
}
