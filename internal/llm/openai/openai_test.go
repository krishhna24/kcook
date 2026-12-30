package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const fakeKey = "test-key-not-real"

func TestMain(m *testing.M) {
	for _, v := range []string{EnvGeminiKey, EnvOpenRouterKey, EnvCloudflareKey, EnvCloudflareAcc, EnvLocalKey} {
		if err := os.Unsetenv(v); err != nil {
			panic(err)
		}
	}
	getenv = func(string) string { return "" }
	os.Exit(m.Run())
}

type reply struct {
	status  int
	file    string
	headers map[string]string
	delay   chan struct{}
}

type recorded struct {
	header http.Header
	body   map[string]any
	path   string
}

type server struct {
	t       *testing.T
	preset  string
	srv     *httptest.Server
	mu      sync.Mutex
	replies []reply
	got     []recorded
}

func newServer(t *testing.T, preset string, replies ...reply) *server {
	t.Helper()
	s := &server{t: t, preset: preset, replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.got = append(s.got, recorded{header: r.Header.Clone(), body: body, path: r.URL.Path})
	if len(s.replies) == 0 {
		s.mu.Unlock()
		http.Error(w, "no more replies", http.StatusTeapot)
		return
	}
	rep := s.replies[0]
	s.replies = s.replies[1:]
	s.mu.Unlock()
	if rep.delay != nil {
		select {
		case <-rep.delay:
		case <-r.Context().Done():
			return
		}
	}
	var data []byte
	if rep.file != "" {
		var err error
		if data, err = os.ReadFile(filepath.Join("testdata", s.preset, rep.file)); err != nil {
			s.t.Errorf("fixture: %v", err)
		}
	}
	for k, v := range rep.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(rep.status)
	if _, err := w.Write(data); err != nil {
		s.t.Errorf("write reply: %v", err)
	}
}

func (s *server) requests() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.got...)
}

func newClient(t *testing.T, preset string, s *server, sleeps *[]time.Duration, mod func(*Options)) *Client {
	t.Helper()
	u, err := url.Parse(s.srv.URL)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		t.Fatalf("refusing non-loopback test server %q", s.srv.URL)
	}
	p, ok := presets[preset]
	if !ok {
		t.Fatalf("no preset %s", preset)
	}
	var mu sync.Mutex
	o := Options{
		Preset: p, APIKey: fakeKey, BaseURL: s.srv.URL + "/v1", HTTPClient: s.srv.Client(), MaxRetries: -1,
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			if sleeps != nil {
				*sleeps = append(*sleeps, d)
			}
			return ctx.Err()
		},
		Jitter: func(d time.Duration) time.Duration { return d },
		Now:    func() time.Time { return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC) },
	}
	if mod != nil {
		mod(&o)
	}
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func userReq(model, text string) llm.Request {
	return llm.Request{Model: model, MaxTokens: 512, Messages: []llm.Message{{Role: llm.RoleUser, Content: text}}}
}

var planSchema = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"arity":{"type":"integer","minimum":-1}},"required":["name"],"additionalProperties":false}`)

func TestGeminiSuccessAndEncoding(t *testing.T) {
	s := newServer(t, "gemini", reply{status: 200, file: "success.json"})
	c := newClient(t, "gemini", s, nil, nil)
	req := userReq("gemini-3.8-flash", "What does instr do?")
	req.System = "You are a careful C programmer."
	req.Temperature, req.Seed, req.Effort = new(0.2), new(int), "low"
	resp, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "instrFunc implements instr(X,Y)." || resp.StopReason != llm.StopEndTurn || resp.Model != "gemini-3.8-flash" {
		t.Fatalf("resp = %+v", resp)
	}
	if u := resp.Usage; u.InputTokens != 1000 || u.CacheReadTokens != 200 || u.OutputTokens != 340 || u.ReasoningTokens != 300 {
		t.Fatalf("usage = %+v", u)
	}
	m := resp.Meta
	if m == nil || m.Provider != "gemini" || m.BaseHost != llm.HostOf(s.srv.URL) || m.RequestedModel != req.Model ||
		m.ServedModel != "gemini-3.8-flash" || m.ModelMismatch || m.Retries != 0 || m.Epoch != "2026-12-29" || m.FinishReason != "stop" {
		t.Fatalf("meta = %+v", m)
	}
	if d := m.Decoding; d == nil || d.Temperature == nil || *d.Temperature != 0.2 || d.Seed != nil || d.Effort != "low" || d.MaxTokens != 512 {
		t.Fatalf("decoding = %+v", m.Decoding)
	}
	got := s.requests()[0]
	if got.path != "/v1/chat/completions" || got.header.Get("authorization") != "Bearer "+fakeKey {
		t.Fatalf("path %s auth %q", got.path, got.header.Get("authorization"))
	}
	b := got.body
	if b["max_tokens"] != 512.0 || b["max_completion_tokens"] != nil || b["seed"] != nil || b["temperature"] != 0.2 ||
		b["reasoning_effort"] != "low" || b["provider"] != nil {
		t.Fatalf("body = %v", b)
	}
	msgs := b["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "What does instr do?" {
		t.Fatalf("messages = %v", msgs)
	}
}

func TestGeminiReasoningCannotBeTurnedOff(t *testing.T) {
	s := newServer(t, "gemini")
	c := newClient(t, "gemini", s, nil, nil)
	req := userReq("gemini-3.8-flash", "x")
	req.Effort = "none"
	_, err := c.Complete(context.Background(), req)
	if !errors.Is(err, ErrReasoningOff) || !errors.Is(err, llm.ErrNotSent) || len(s.requests()) != 0 {
		t.Fatalf("err = %v, %d requests", err, len(s.requests()))
	}
	s2 := newServer(t, "gemini", reply{status: 200, file: "success.json"})
	c2 := newClient(t, "gemini", s2, nil, nil)
	req.Model = "gemini-2.5-flash-lite"
	if _, err := c2.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s2.requests()[0].body["reasoning_effort"] != "none" {
		t.Fatalf("body = %v", s2.requests()[0].body)
	}
}

func TestJSONSchema(t *testing.T) {
	s := newServer(t, "gemini", reply{status: 200, file: "json_schema.json"}, reply{status: 200, file: "json_schema_bad.json"})
	c := newClient(t, "gemini", s, nil, nil)
	req := userReq("gemini-3.8-flash", "Describe instr as JSON.")
	req.JSONSchema = planSchema
	resp, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != llm.StopEndTurn || resp.Content != `{"name":"instrFunc","arity":2}` || resp.Meta.Decoding.JSONMode != "json_schema" {
		t.Fatalf("resp = %+v", resp)
	}
	rf := s.requests()[0].body["response_format"].(map[string]any)
	js := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["name"] != "reply" || js["schema"].(map[string]any)["type"] != "object" {
		t.Fatalf("response_format = %v", rf)
	}
	resp, err = c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != llm.StopSchemaFailed || !strings.Contains(resp.StopDetail, "$.name") {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestCloudflareJSONObjectFallback(t *testing.T) {
	s := newServer(t, "cloudflare", reply{status: 200, file: "json_object.json"})
	c := newClient(t, "cloudflare", s, nil, nil)
	req := userReq("@cf/openai/gpt-oss-120b", "Describe instr.")
	req.System = "Be brief."
	req.JSONSchema = planSchema
	resp, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != llm.StopEndTurn || resp.Content != `{"name": "instrFunc", "arity": 2}` || resp.Meta.Decoding.JSONMode != "json_object" {
		t.Fatalf("resp = %+v", resp)
	}
	b := s.requests()[0].body
	if b["response_format"].(map[string]any)["type"] != "json_object" {
		t.Fatalf("response_format = %v", b["response_format"])
	}
	sys := b["messages"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(sys, "Be brief.") || !strings.Contains(sys, `"additionalProperties":false`) {
		t.Fatalf("system = %q", sys)
	}
}

func TestToolCallRoundTrip(t *testing.T) {
	s := newServer(t, "gemini", reply{status: 200, file: "tool_call.json"}, reply{status: 200, file: "success.json"})
	c := newClient(t, "gemini", s, nil, nil)
	req := userReq("gemini-3.8-flash", "Find instrFunc.")
	req.Tools = []llm.Tool{
		{Name: "grep", Description: "search", InputSchema: json.RawMessage(`{"type":"object","properties":{"pattern":{"type":"string"}}}`)},
		{Name: "noargs"},
	}
	r1, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r1.StopReason != llm.StopToolUse || len(r1.ToolCalls) != 1 || r1.ToolCalls[0].ID != "call_0" || r1.ToolCalls[0].Name != "grep" {
		t.Fatalf("r1 = %+v", r1)
	}
	var in map[string]string
	if err := json.Unmarshal(r1.ToolCalls[0].Input, &in); err != nil || in["file"] != "src/func.c" {
		t.Fatalf("input = %s (%v)", r1.ToolCalls[0].Input, err)
	}
	tools := s.requests()[0].body["tools"].([]any)
	fn := tools[1].(map[string]any)["function"].(map[string]any)
	if tools[0].(map[string]any)["type"] != "function" || fn["parameters"].(map[string]any)["type"] != "object" {
		t.Fatalf("tools = %v", tools)
	}

	req.Messages = append(req.Messages, assistant(r1),
		llm.Message{Role: llm.RoleTool, ToolCallID: "call_0", Content: "no match", IsError: true})
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.requests()[1].body["messages"].([]any)
	asst := msgs[1].(map[string]any)
	tc := asst["tool_calls"].([]any)[0].(map[string]any)
	if asst["role"] != "assistant" || tc["extra_content"] == nil {
		t.Fatalf("assistant echo = %v", asst)
	}
	tool := msgs[2].(map[string]any)
	if tool["role"] != "tool" || tool["tool_call_id"] != "call_0" || tool["content"] != "ERROR: no match" {
		t.Fatalf("tool message = %v", tool)
	}
}

func TestAssistantWithoutProviderContent(t *testing.T) {
	s := newServer(t, "local", reply{status: 200, file: "success.json"})
	c := newClient(t, "local", s, nil, func(o *Options) { o.APIKey = "" })
	req := userReq("qwen", "go on")
	req.Messages = append(req.Messages,
		llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "t1", Name: "grep"}}},
		llm.Message{Role: llm.RoleTool, ToolCallID: "t1", Content: "x"})
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got := s.requests()[0]
	if got.header.Get("authorization") != "" {
		t.Fatal("local without a key must send no Authorization header")
	}
	a := got.body["messages"].([]any)[1].(map[string]any)
	fn := a["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if a["content"] != nil || fn["arguments"] != "{}" {
		t.Fatalf("assistant = %v", a)
	}
}

func TestLocalDecode(t *testing.T) {
	s := newServer(t, "local", reply{status: 200, file: "success.json"}, reply{status: 200, file: "tool_call.json"})
	c := newClient(t, "local", s, nil, nil)
	req := userReq("Qwen3.6-35B-A3B-UD-Q4_K_XL.gguf", "write instrFunc")
	req.Seed, req.Effort = new(int), "none"
	resp, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != llm.StopMaxTokens || resp.Usage.CacheReadTokens != 40 || resp.Usage.InputTokens != 4 || resp.Meta.Decoding.Seed == nil {
		t.Fatalf("resp = %+v meta %+v", resp, resp.Meta)
	}
	b := s.requests()[0].body
	if b["seed"] != 0.0 || b["reasoning_effort"] != "none" || b["max_tokens"] != 512.0 {
		t.Fatalf("body = %v", b)
	}
	resp, err = c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var s2 string
	if resp.StopReason != llm.StopToolUse || json.Unmarshal(resp.ToolCalls[0].Input, &s2) != nil || s2 != `{"pattern": "instr"` {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestOpenRouterRoutingAndUpstream(t *testing.T) {
	s := newServer(t, "openrouter", reply{status: 200, file: "success.json"})
	c := newClient(t, "openrouter", s, nil, nil)
	req := userReq("z-ai/glm-5.3:free", "hi")
	req.Effort, req.Seed = "max", new(int)
	resp, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Meta.Upstream != "Chutes" || resp.Meta.ModelMismatch || resp.Usage.ReasoningTokens != 120 || resp.StopDetail != "stop" {
		t.Fatalf("resp = %+v meta = %+v", resp, resp.Meta)
	}
	got := s.requests()[0]
	b := got.body
	prov := b["provider"].(map[string]any)
	if prov["allow_fallbacks"] != false || prov["require_parameters"] != true {
		t.Fatalf("provider = %v", prov)
	}
	if b["max_completion_tokens"] != 512.0 || b["max_tokens"] != nil || b["seed"] != 0.0 ||
		b["reasoning"].(map[string]any)["effort"] != "high" || b["reasoning_effort"] != nil {
		t.Fatalf("body = %v", b)
	}
	if got.header.Get("X-OpenRouter-Metadata") != "enabled" {
		t.Fatal("metadata header missing")
	}
}

func TestOpenRouterFreeOnly(t *testing.T) {
	s := newServer(t, "openrouter", reply{status: 200, file: "success.json"})
	c := newClient(t, "openrouter", s, nil, nil)
	if _, err := c.Complete(context.Background(), userReq("z-ai/glm-5.3", "x")); !errors.Is(err, ErrPaidModel) || !errors.Is(err, llm.ErrNotSent) {
		t.Fatalf("err = %v", err)
	}
	paid := newClient(t, "openrouter", s, nil, func(o *Options) { o.AllowPaidModels = true })
	if _, err := paid.Complete(context.Background(), userReq("z-ai/glm-5.3", "x")); err != nil {
		t.Fatal(err)
	}
}

func TestServedModelMismatch(t *testing.T) {
	s := newServer(t, "openrouter", reply{status: 200, file: "served_other_model.json"})
	c := newClient(t, "openrouter", s, nil, nil)
	resp, err := c.Complete(context.Background(), userReq("z-ai/glm-5.3:free", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Meta.ModelMismatch || resp.Meta.ServedModel != "z-ai/glm-5.2" {
		t.Fatalf("meta = %+v", resp.Meta)
	}
}

func TestRetryAfter429(t *testing.T) {
	var sleeps []time.Duration
	s := newServer(t, "gemini",
		reply{status: 429, file: "error_429_rate.json", headers: map[string]string{"retry-after": "7"}},
		reply{status: 200, file: "success.json"})
	c := newClient(t, "gemini", s, &sleeps, nil)
	resp, err := c.Complete(context.Background(), userReq("gemini-3.8-flash", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sleeps) != 1 || sleeps[0] != 7*time.Second || resp.Meta.Retries != 1 || len(s.requests()) != 2 {
		t.Fatalf("sleeps %v retries %d", sleeps, resp.Meta.Retries)
	}
}

func TestRateLimitGivesUp(t *testing.T) {
	var sleeps []time.Duration
	s := newServer(t, "openrouter",
		reply{status: 429, file: "error_429_minute.json"}, reply{status: 429, file: "error_429_minute.json"},
		reply{status: 429, file: "error_429_minute.json"})
	c := newClient(t, "openrouter", s, &sleeps, nil)
	_, err := c.Complete(context.Background(), userReq("z-ai/glm-5.3:free", "x"))
	var e *Error
	if !errors.As(err, &e) || llm.ClassOf(err) != llm.ClassRateLimit || e.Attempts != 3 || llm.RetriesOf(err) != 2 {
		t.Fatalf("err = %v", err)
	}
	if len(sleeps) != 2 || sleeps[0] != time.Second || sleeps[1] != 2*time.Second {
		t.Fatalf("backoff = %v", sleeps)
	}
	if e.Type != "rate_limit_exceeded" {
		t.Fatalf("type = %q", e.Type)
	}
}

func TestDailyQuota(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset := strconv.FormatInt(now.Add(12*time.Hour).UnixMilli(), 10)
	cases := []struct {
		preset, file string
		headers      map[string]string
	}{
		{"gemini", "error_429_quota.json", nil},
		{"gemini", "error_429_rpc_daily.json", nil},
		{"openrouter", "error_429_daily.json", map[string]string{"X-RateLimit-Limit": "50", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}},
		{"openrouter", "error_429_minute.json", map[string]string{"X-RateLimit-Reset": reset}},
		{"cloudflare", "error_429_daily.json", nil},
	}
	for _, tc := range cases {
		t.Run(tc.preset+"/"+tc.file, func(t *testing.T) {
			var sleeps []time.Duration
			s := newServer(t, tc.preset, reply{status: 429, file: tc.file, headers: tc.headers}, reply{status: 200, file: "success.json"})
			c := newClient(t, tc.preset, s, &sleeps, nil)
			model := map[string]string{"gemini": "gemini-3.8-flash", "openrouter": "z-ai/glm-5.3:free", "cloudflare": "@cf/openai/gpt-oss-120b"}[tc.preset]
			_, err := c.Complete(context.Background(), userReq(model, "x"))
			if llm.ClassOf(err) != llm.ClassQuotaExhausted {
				t.Fatalf("err = %v (class %s)", err, llm.ClassOf(err))
			}
			if len(s.requests()) != 1 || len(sleeps) != 0 {
				t.Fatalf("a daily quota must not be retried: %d requests, sleeps %v", len(s.requests()), sleeps)
			}
		})
	}
}

func TestFatalErrorsNotRetried(t *testing.T) {
	cases := []struct {
		preset, file string
		status       int
		class        llm.ErrorClass
	}{
		{"openrouter", "error_402.json", 402, llm.ClassPaymentRequired},
		{"gemini", "error_402.json", 402, llm.ClassPaymentRequired},
		{"openrouter", "error_404.json", 404, llm.ClassModelGone},
		{"gemini", "error_404.json", 404, llm.ClassModelGone},
		{"cloudflare", "error_401.json", 401, llm.ClassAuth},
		{"local", "error_400.json", 400, llm.ClassBadRequest},
		{"gemini", "", 410, llm.ClassModelGone},
	}
	for _, tc := range cases {
		t.Run(tc.preset+"/"+strconv.Itoa(tc.status), func(t *testing.T) {
			s := newServer(t, tc.preset, reply{status: tc.status, file: tc.file}, reply{status: 200, file: "success.json"})
			c := newClient(t, tc.preset, s, nil, func(o *Options) { o.AllowPaidModels = true })
			_, err := c.Complete(context.Background(), userReq("m:free", "x"))
			if llm.ClassOf(err) != tc.class || len(s.requests()) != 1 {
				t.Fatalf("err = %v (class %s), %d requests", err, llm.ClassOf(err), len(s.requests()))
			}
			if errors.Is(err, llm.ErrNotSent) {
				t.Fatal("a sent request must not match ErrNotSent")
			}
		})
	}
}

func Test503RetriedThenServerError(t *testing.T) {
	var sleeps []time.Duration
	s := newServer(t, "local", reply{status: 503, file: "error_503_loading.json"}, reply{status: 503, file: "error_503_loading.json"},
		reply{status: 200, file: "success.json"})
	c := newClient(t, "local", s, &sleeps, nil)
	resp, err := c.Complete(context.Background(), userReq("q", "x"))
	if err != nil || resp.Meta.Retries != 2 || len(sleeps) != 2 {
		t.Fatalf("err %v retries %v sleeps %v", err, resp.Meta, sleeps)
	}

	s2 := newServer(t, "gemini", reply{status: 503, file: "error_503.json"})
	c2 := newClient(t, "gemini", s2, nil, func(o *Options) { o.MaxRetries = 0 })
	_, err = c2.Complete(context.Background(), userReq("gemini-3.8-flash", "x"))
	if llm.ClassOf(err) != llm.ClassServer || !llm.ClassOf(err).IsTransient() {
		t.Fatalf("err = %v", err)
	}

	s3 := newServer(t, "openrouter", reply{status: 503, file: "error_503.json", headers: map[string]string{"retry-after": "600"}})
	c3 := newClient(t, "openrouter", s3, nil, nil)
	_, err = c3.Complete(context.Background(), userReq("a:free", "x"))
	var e *Error
	if !errors.As(err, &e) || e.RetryAfter != 10*time.Minute || len(s3.requests()) != 1 {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorInside200(t *testing.T) {
	s := newServer(t, "openrouter", reply{status: 200, file: "error_in_200.json"}, reply{status: 200, file: "success.json"})
	c := newClient(t, "openrouter", s, nil, nil)
	resp, err := c.Complete(context.Background(), userReq("z-ai/glm-5.3:free", "x"))
	if err != nil || resp.Meta.Retries != 1 {
		t.Fatalf("err = %v", err)
	}
	s2 := newServer(t, "openrouter", reply{status: 200, file: "error_in_200.json"})
	c2 := newClient(t, "openrouter", s2, nil, func(o *Options) { o.MaxRetries = 0 })
	_, err = c2.Complete(context.Background(), userReq("z-ai/glm-5.3:free", "x"))
	var e *Error
	if !errors.As(err, &e) || e.StatusCode != http.StatusBadGateway || e.Class != llm.ClassServer || e.Upstream != "Chutes" {
		t.Fatalf("err = %v", err)
	}
}

func TestInvalidAndNetwork(t *testing.T) {
	s := newServer(t, "local", reply{status: 200})
	c := newClient(t, "local", s, nil, nil)
	if _, err := c.Complete(context.Background(), userReq("q", "x")); llm.ClassOf(err) != llm.ClassInvalidResponse {
		t.Fatalf("err = %v", err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	var sleeps []time.Duration
	c2 := newClient(t, "local", s, &sleeps, func(o *Options) { o.BaseURL = url; o.HTTPClient = http.DefaultClient })
	_, err := c2.Complete(context.Background(), userReq("q", "x"))
	if llm.ClassOf(err) != llm.ClassNetwork || len(sleeps) != 2 {
		t.Fatalf("err = %v, sleeps %v", err, sleeps)
	}
}

func TestCancellation(t *testing.T) {
	s := newServer(t, "gemini")
	c := newClient(t, "gemini", s, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Complete(ctx, userReq("gemini-3.8-flash", "x"))
	if !errors.Is(err, context.Canceled) || !errors.Is(err, llm.ErrNotSent) || len(s.requests()) != 0 {
		t.Fatalf("pre-cancelled: err = %v", err)
	}

	block := make(chan struct{})
	defer close(block)
	s2 := newServer(t, "gemini", reply{status: 200, file: "success.json", delay: block})
	c2 := newClient(t, "gemini", s2, nil, nil)
	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() {
		for len(s2.requests()) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel2()
	}()
	_, err = c2.Complete(ctx2, userReq("gemini-3.8-flash", "x"))
	if !errors.Is(err, context.Canceled) || llm.ClassOf(err) != llm.ClassCanceled || errors.Is(err, llm.ErrNotSent) {
		t.Fatalf("in-flight: err = %v", err)
	}

	s3 := newServer(t, "gemini", reply{status: 503, file: "error_503.json", headers: map[string]string{"retry-after": "30"}})
	ctx3, cancel3 := context.WithCancel(context.Background())
	c3 := newClient(t, "gemini", s3, nil, func(o *Options) {
		o.Sleep = func(ctx context.Context, d time.Duration) error { cancel3(); return llm.Sleep(ctx, d) }
	})
	if _, err := c3.Complete(ctx3, userReq("gemini-3.8-flash", "x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("during backoff: err = %v", err)
	}
}

func TestNewChecks(t *testing.T) {
	for _, name := range []string{"gemini", "openrouter", "cloudflare"} {
		if _, err := New(Options{Preset: presets[name]}); !errors.Is(err, ErrNoAPIKey) {
			t.Fatalf("%s without key: %v", name, err)
		}
	}
	if _, err := New(Options{Preset: presets["cloudflare"], APIKey: fakeKey}); err == nil || !strings.Contains(err.Error(), EnvCloudflareAcc) {
		t.Fatalf("cloudflare without account: %v", err)
	}
	old := getenv
	getenv = func(k string) string {
		return map[string]string{EnvCloudflareAcc: "acct123", EnvCloudflareKey: fakeKey}[k]
	}
	defer func() { getenv = old }()
	c, err := New(Options{Preset: presets["cloudflare"]})
	if err != nil || c.endpoint != "https://api.cloudflare.com/client/v4/accounts/acct123/ai/v1/chat/completions" || c.host != "api.cloudflare.com" {
		t.Fatalf("cloudflare: %v %+v", err, c)
	}
	l, err := New(Options{Preset: presets["local"]})
	if err != nil || l.endpoint != "http://127.0.0.1:9931/v1/chat/completions" || l.o.APIKey != "" {
		t.Fatalf("local: %v", err)
	}
	if _, err := New(Options{}); err == nil {
		t.Fatal("no preset: want error")
	}
	if _, err := New(Options{Preset: presets["local"], BaseURL: "ftp://x"}); err == nil {
		t.Fatal("bad scheme: want error")
	}
	s := newServer(t, "local")
	c2 := newClient(t, "local", s, nil, nil)
	for _, r := range []llm.Request{
		{MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleUser, Content: "x"}}},
		{Model: "m", Messages: []llm.Message{{Role: llm.RoleUser, Content: "x"}}},
		{Model: "m", MaxTokens: 1},
		{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleTool, Content: "x"}}},
		{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleUser}}},
		{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: "bot", Content: "x"}}},
		{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleUser, Content: "x"}}, JSONSchema: json.RawMessage(`{`)},
	} {
		if _, err := c2.Complete(context.Background(), r); !errors.Is(err, llm.ErrNotSent) {
			t.Fatalf("%+v: err = %v", r, err)
		}
	}
	if len(s.requests()) != 0 {
		t.Fatal("invalid requests were sent")
	}
}

func TestRegisteredPresets(t *testing.T) {
	for _, name := range []string{"gemini", "openrouter", "cloudflare", "local"} {
		info, ok := llm.LookupProviderInfo(name)
		if !ok || !info.Free || info.DefaultBaseURL == "" {
			t.Fatalf("%s: info %+v", name, info)
		}
		found := false
		for _, n := range llm.Providers() {
			found = found || n == name
		}
		if !found {
			t.Fatalf("%s not registered", name)
		}
	}
	if info, _ := llm.LookupProviderInfo("cloudflare"); len(info.ExtraEnv) != 1 || info.ExtraEnv[0] != EnvCloudflareAcc {
		t.Fatalf("cloudflare extra env = %v", info.ExtraEnv)
	}
	if _, err := llm.NewProvider("gemini", llm.ProviderConfig{}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("factory without key: %v", err)
	}
	if !IsPreset("local") || IsPreset("anthropic") {
		t.Fatal("IsPreset")
	}
}

func TestStackRecordReplay(t *testing.T) {
	s := newServer(t, "gemini", reply{status: 200, file: "success.json"}, reply{status: 200, file: "json_schema.json"})
	dir := t.TempDir()
	old := getenv
	getenv = func(k string) string { return map[string]string{EnvGeminiKey: fakeKey}[k] }
	zero := 0
	cfg := llm.ProviderConfig{BaseURL: s.srv.URL + "/v1", MaxRetries: &zero}
	model := "gemini-3.8-flash"
	rec, err := llm.New(llm.Options{
		ProviderName: "gemini", ProviderConfig: cfg, Mode: llm.ModeRecord, CassetteDir: dir,
		CapUSD: 1, Prices: ZeroPrices(model), MaxCalls: 2,
	})
	getenv = old
	if err != nil {
		t.Fatal(err)
	}
	req := userReq(model, "same prompt")
	r0, err := rec.Complete(llm.WithAttempt(context.Background(), 0), req)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := rec.Complete(llm.WithAttempt(context.Background(), 1), req)
	if err != nil {
		t.Fatal(err)
	}
	if r0.Content == r1.Content || r0.Meta.CassetteKey == r1.Meta.CassetteKey || r1.Meta.Attempt != 1 {
		t.Fatalf("attempts collapsed: %q %q", r0.Content, r1.Content)
	}
	_, err = rec.Complete(llm.WithAttempt(context.Background(), 2), req)
	if rec.Spent() != 0 || !errors.Is(err, llm.ErrLimitExceeded) || !errors.Is(err, llm.ErrBudgetExceeded) || rec.Remaining() != 0 || len(s.requests()) != 2 {
		t.Fatalf("spent %v err %v remaining %v requests %d", rec.Spent(), err, rec.Remaining(), len(s.requests()))
	}

	rep, err := llm.New(llm.Options{
		ProviderName: "gemini", ProviderConfig: llm.ProviderConfig{BaseURL: s.srv.URL + "/v1"},
		Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 1, Prices: ZeroPrices(model), MaxCalls: 10,
	})
	if err != nil {
		t.Fatalf("replay must not need a key: %v", err)
	}
	for i, want := range []llm.Response{r0, r1} {
		got, err := rep.Complete(llm.WithAttempt(context.Background(), i), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Content != want.Content || !got.Meta.Replayed || want.Meta == nil || got.Meta.Epoch != want.Meta.Epoch || got.Meta.Epoch == "" || got.Meta.Provider != "gemini" ||
			got.Meta.Decoding == nil || got.Meta.ServedModel != model {
			t.Fatalf("attempt %d replay = %+v meta %+v", i, got, got.Meta)
		}
	}
	if _, err := rep.Complete(llm.WithAttempt(context.Background(), 2), req); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("attempt 2: %v", err)
	}
	other, _ := llm.New(llm.Options{ProviderName: "gemini", Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 1, Prices: ZeroPrices(model)})
	if _, err := other.Complete(context.Background(), req); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("other host: %v", err)
	}
	orp, _ := llm.New(llm.Options{
		ProviderName: "openrouter", ProviderConfig: llm.ProviderConfig{BaseURL: s.srv.URL + "/v1"},
		Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 1, Prices: ZeroPrices(model),
	})
	if _, err := orp.Complete(context.Background(), req); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("other provider: %v", err)
	}
}

func TestPrices(t *testing.T) {
	z := ZeroPrices("a", "b")
	if p, err := z.Lookup("a"); err != nil || p.Cost(llm.Usage{InputTokens: 1e6, OutputTokens: 1e6}) != 0 {
		t.Fatal("zero prices")
	}
	est := ListPriceEstimates()
	usd := est["gemini-3.8-flash"].Cost(llm.Usage{InputTokens: 1_000_000, OutputTokens: 100_000, CacheReadTokens: 1_000_000})
	if usd < 2.39 || usd > 2.41 {
		t.Fatalf("estimate = %v", usd)
	}
	if _, ok := est["z-ai/glm-5.3:free"]; ok {
		t.Fatal("OpenRouter free models have no list price")
	}
	if !strings.Contains(ListPricesNote, ListPricesVerified) {
		t.Fatal("note must carry the date")
	}
}

func TestValidate(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["steps"],"properties":{
		"steps":{"type":"array","minItems":1,"maxItems":2,"items":{"type":"object","required":["op"],"properties":{
			"op":{"enum":["grep","edit"]},"n":{"type":["integer","null"],"maximum":3},"s":{"type":"string","minLength":1,"pattern":"^[a-z]+$"}}}},
		"mode":{"anyOf":[{"const":"fast"},{"type":"integer"}]},
		"pick":{"oneOf":[{"type":"string"},{"type":"number"}]}},
		"additionalProperties":{"type":"boolean"}}`)
	good := []string{
		`{"steps":[{"op":"grep"}]}`,
		`{"steps":[{"op":"edit","n":null,"s":"abc"}],"mode":"fast","extra":true,"pick":"x"}`,
		`{"steps":[{"op":"edit","n":3}],"mode":7,"pick":1.5}`,
	}
	bad := []string{
		`{"steps":[]}`, `{"steps":[{"op":"rm"}]}`, `{"steps":[{"op":"grep","n":4}]}`, `{"steps":[{"op":"grep","n":1.5}]}`,
		`{"steps":[{"op":"grep","s":""}]}`, `{"steps":[{"op":"grep","s":"A"}]}`, `{}`, `{"steps":[{"op":"grep"}],"extra":1}`,
		`{"steps":[{"op":"grep"}],"mode":"slow"}`, `{"steps":[{"op":"grep"},{"op":"grep"},{"op":"grep"}]}`, `not json`, `[1]`,
	}
	for _, g := range good {
		if err := Validate(schema, []byte(g)); err != nil {
			t.Errorf("%s: %v", g, err)
		}
	}
	for _, b := range bad {
		if err := Validate(schema, []byte(b)); err == nil {
			t.Errorf("%s: want error", b)
		}
	}
	if Validate(json.RawMessage(`{"$ref":"#/x"}`), []byte(`5`)) != nil {
		t.Error("unsupported keywords must be ignored")
	}
	if stripFence("```json\n{\"a\":1}\n```") != `{"a":1}` || stripFence(`{"a":1}`) != `{"a":1}` {
		t.Error("stripFence")
	}
}

func assistant(r llm.Response) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: r.Content, ToolCalls: r.ToolCalls, ProviderContent: r.ProviderContent}
}
