package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const (
	busyModel  = "gemini-3.8-flash"
	spareModel = "gemini-3.5-flash-lite"
)

type modelServer struct {
	srv    *httptest.Server
	mu     sync.Mutex
	models []string
}

func newModelServer(t *testing.T, status map[string]int) *modelServer {
	t.Helper()
	s := &modelServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.models = append(s.models, body.Model)
		s.mu.Unlock()
		w.Header().Set("content-type", "application/json")
		switch code := status[body.Model]; code {
		case 0:
			_, _ = io.WriteString(w, `{"id":"gen-1","model":"`+body.Model+`","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
		case http.StatusServiceUnavailable:
			w.Header().Set("retry-after", "0")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"error":{"code":503,"message":"This model is currently experiencing high demand. Spikes in demand are usually temporary. Please try again later.","status":"UNAVAILABLE"}}`)
		default:
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"error":{"code":`+strconv.Itoa(code)+`,"message":"Quota exceeded for metric: generate_content_free_tier_requests, limit: 0","status":"RESOURCE_EXHAUSTED"}}`)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *modelServer) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.models)
}

func fallbackStack(t *testing.T, s *modelServer, mode llm.Mode, dir string) *llm.Budget {
	t.Helper()
	o := llm.Options{
		ProviderName: "gemini", ProviderConfig: llm.ProviderConfig{BaseURL: s.srv.URL}, Mode: mode, CassetteDir: dir,
		CapUSD: 1, Prices: ZeroPrices(busyModel, spareModel), MaxCalls: 5, FallbackModels: []string{spareModel},
	}
	if mode != llm.ModeReplay {
		c, err := New(Options{
			Preset: presets["gemini"], APIKey: fakeKey, BaseURL: s.srv.URL, HTTPClient: s.srv.Client(), MaxRetries: 2,
			Sleep: func(context.Context, time.Duration) error { return nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		o.Provider = c
	}
	b, err := llm.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFallbackOnOverloadRecordsAndReplays(t *testing.T) {
	s := newModelServer(t, map[string]int{busyModel: http.StatusServiceUnavailable})
	dir := t.TempDir()
	req := userReq(busyModel, "x")

	resp, err := fallbackStack(t, s, llm.ModeRecord, dir).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{busyModel, busyModel, busyModel, spareModel}; !slices.Equal(s.sent(), want) {
		t.Fatalf("sent %v, want three tries of the busy model, then the spare", s.sent())
	}
	m := resp.Meta
	if m.RequestedModel != busyModel || m.ServedModel != spareModel || m.FallbackModel != spareModel || !m.ModelMismatch {
		t.Fatalf("meta %+v", m)
	}

	raw, err := os.ReadFile(filepath.Join(dir, m.CassetteKey+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cas struct {
		Request  llm.Request  `json:"request"`
		Response llm.Response `json:"response"`
	}
	if err := json.Unmarshal(raw, &cas); err != nil {
		t.Fatal(err)
	}
	if cas.Request.Model != busyModel || cas.Response.Model != spareModel || cas.Response.Meta.FallbackModel != spareModel {
		t.Fatalf("cassette request %s, response %s, fallback %s", cas.Request.Model, cas.Response.Model, cas.Response.Meta.FallbackModel)
	}

	before := len(s.sent())
	again, err := fallbackStack(t, s, llm.ModeReplay, dir).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.sent()) != before || !again.Meta.Replayed || again.Meta.FallbackModel != spareModel || !again.Meta.ModelMismatch {
		t.Fatalf("replay meta %+v, %d new requests", again.Meta, len(s.sent())-before)
	}
}

func TestNoFallbackOnQuotaOrBadRequest(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusBadRequest} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			s := newModelServer(t, map[string]int{busyModel: code})
			_, err := fallbackStack(t, s, llm.ModePassthrough, "").Complete(context.Background(), userReq(busyModel, "x"))
			if err == nil || llm.IsOverloaded(err) || slices.Contains(s.sent(), spareModel) {
				t.Fatalf("err %v, sent %v", err, s.sent())
			}
		})
	}
}

func TestFallbackAllOverloaded(t *testing.T) {
	s := newModelServer(t, map[string]int{busyModel: http.StatusServiceUnavailable, spareModel: http.StatusServiceUnavailable})
	_, err := fallbackStack(t, s, llm.ModePassthrough, "").Complete(context.Background(), userReq(busyModel, "x"))
	var e *Error
	if !errors.As(err, &e) || e.StatusCode != http.StatusServiceUnavailable || !llm.IsOverloaded(err) || len(s.sent()) != 6 {
		t.Fatalf("err %v, sent %v", err, s.sent())
	}
}
