package anthropic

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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const fakeKey = "sk-ant-test-not-a-real-key"

func TestMain(m *testing.M) {
	for _, v := range []string{EnvAPIKey, EnvBaseURL} {
		if err := os.Unsetenv(v); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

type reply struct {
	status  int
	file    string
	headers map[string]string
}

type server struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	replies []reply
	got     []recorded
}

type recorded struct {
	header http.Header
	body   map[string]any
	raw    []byte
}

func newServer(t *testing.T, replies ...reply) *server {
	t.Helper()
	s := &server{t: t, replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.got = append(s.got, recorded{header: r.Header.Clone(), body: body, raw: raw})
	if r.Method != http.MethodPost || r.URL.Path != messagesPath {
		s.mu.Unlock()
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		return
	}
	if len(s.replies) == 0 {
		s.mu.Unlock()
		http.Error(w, "no more replies", http.StatusTeapot)
		return
	}
	rep := s.replies[0]
	s.replies = s.replies[1:]
	s.mu.Unlock()

	data, err := os.ReadFile(filepath.Join("testdata", rep.file))
	if err != nil {
		s.t.Errorf("fixture: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for k, v := range rep.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("content-type", "application/json")
	w.Header().Set("request-id", "req_header_id")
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

func newClient(t *testing.T, s *server, sleeps *[]time.Duration, mod func(*Options)) *Client {
	t.Helper()
	u, err := url.Parse(s.srv.URL)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		t.Fatalf("refusing non-loopback test server %q", s.srv.URL)
	}
	var mu sync.Mutex
	o := Options{
		APIKey:     fakeKey,
		BaseURL:    s.srv.URL,
		HTTPClient: s.srv.Client(),
		MaxRetries: -1,
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			if sleeps != nil {
				*sleeps = append(*sleeps, d)
			}
			return ctx.Err()
		},
		Jitter: func(d time.Duration) time.Duration { return d },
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

func userReq(text string) llm.Request {
	return llm.Request{Model: ModelOpus, MaxTokens: 1024, Messages: []llm.Message{{Role: llm.RoleUser, Content: text}}}
}

func TestNewWithoutKey(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	_, err := New(Options{})
	if !errors.Is(err, ErrNoAPIKey) || !strings.Contains(err.Error(), EnvAPIKey) {
		t.Fatalf("err = %v, want ErrNoAPIKey naming %s", err, EnvAPIKey)
	}
	t.Setenv(EnvAPIKey, "   ")
	if _, err := New(Options{}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("blank key: err = %v", err)
	}
	if _, err := llm.NewProvider(ProviderName, llm.ProviderConfig{}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("factory: err = %v", err)
	}
}

func TestKeyFromEnvironment(t *testing.T) {
	s := newServer(t, reply{200, "structured.json", nil})
	t.Setenv(EnvAPIKey, fakeKey+"-env")
	c, err := New(Options{BaseURL: s.srv.URL, HTTPClient: s.srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), userReq("hi")); err != nil {
		t.Fatal(err)
	}
	if got := s.requests()[0].header.Get("x-api-key"); got != fakeKey+"-env" {
		t.Fatalf("x-api-key = %q", got)
	}
}

func TestTextWithCacheWriteThenRead(t *testing.T) {
	s := newServer(t, reply{200, "text_cached.json", nil}, reply{200, "text_cache_hit.json", nil})
	c := newClient(t, s, nil, nil)
	req := llm.Request{
		Model:       ModelOpus,
		System:      "You are kcook's planner.\n<repository>...</repository>",
		CacheSystem: true,
		MaxTokens:   1024,
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "stable repository context", Cache: true},
			{Role: llm.RoleUser, Content: "Hello, world"},
		},
	}
	r1, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r1.Content != "Hi! My name is Claude." || r1.StopReason != llm.StopEndTurn || r1.ID != "msg_013Zva2CMHLNnXjNJJKqJ2EF" || r1.Model != ModelOpus {
		t.Fatalf("r1 = %+v", r1)
	}
	if r1.Usage != (llm.Usage{InputTokens: 44, OutputTokens: 503, CacheWriteTokens: 2051}) {
		t.Fatalf("r1 usage = %+v", r1.Usage)
	}
	r2, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Usage != (llm.Usage{InputTokens: 12, OutputTokens: 9, CacheReadTokens: 2051}) {
		t.Fatalf("r2 usage = %+v", r2.Usage)
	}

	got := s.requests()[0]
	for k, want := range map[string]string{"x-api-key": fakeKey, "anthropic-version": APIVersion, "content-type": "application/json"} {
		if v := got.header.Get(k); v != want {
			t.Errorf("header %s = %q, want %q", k, v, want)
		}
	}
	sys := got.body["system"].([]any)[0].(map[string]any)
	if sys["type"] != "text" || sys["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Errorf("system = %v", sys)
	}
	msgs := got.body["messages"].([]any)
	first := msgs[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if first["cache_control"] == nil {
		t.Errorf("first user block has no cache_control: %v", first)
	}
	if second := msgs[1].(map[string]any)["content"]; second != "Hello, world" {
		t.Errorf("second user content = %v (want a plain string)", second)
	}
	if _, ok := got.body["temperature"]; ok {
		t.Error("temperature sent")
	}
	if got.body["max_tokens"].(float64) != 1024 || got.body["model"] != ModelOpus {
		t.Errorf("body = %s", got.raw)
	}
}

func TestToolUseRoundTrip(t *testing.T) {
	s := newServer(t, reply{200, "tool_use.json", nil}, reply{200, "text_cache_hit.json", nil})
	c := newClient(t, s, nil, nil)
	tool := llm.Tool{Name: "read_symbol", Description: "Read a symbol", InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)}
	req := userReq("What does instr() call?")
	req.Tools = []llm.Tool{tool, {Name: "finish"}}
	r1, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r1.StopReason != llm.StopToolUse || len(r1.ToolCalls) != 1 {
		t.Fatalf("r1 = %+v", r1)
	}
	tc := r1.ToolCalls[0]
	if tc.ID != "toolu_01D7FLrfh4GYq7yT1ULFeyMV" || tc.Name != "read_symbol" || string(tc.Input) != `{"name": "instrFunc", "hops": 1}` {
		t.Fatalf("tool call = %+v (%s)", tc, tc.Input)
	}
	if r1.Content != "I'll look up the callback." || len(r1.ProviderContent) == 0 {
		t.Fatalf("content = %q provider = %s", r1.Content, r1.ProviderContent)
	}

	req.Messages = append(req.Messages, assistant(r1),
		llm.Message{Role: llm.RoleTool, ToolCallID: tc.ID, Content: "static void instrFunc(...)"},
		llm.Message{Role: llm.RoleTool, ToolCallID: "toolu_other", Content: "not found", IsError: true})
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	body := s.requests()[1].body
	tools := s.requests()[0].body["tools"].([]any)
	if tools[1].(map[string]any)["input_schema"].(map[string]any)["type"] != "object" {
		t.Errorf("schemaless tool got input_schema %v", tools[1])
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %d: %v", len(msgs), msgs)
	}
	asst := msgs[1].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["type"] != "thinking" || asst[0].(map[string]any)["signature"] != "ErUBCkYIBRgCIkB0bS1zaWduYXR1cmUtZm9yLXRlc3Rz" {
		t.Errorf("thinking block not echoed: %v", asst[0])
	}
	results := msgs[2].(map[string]any)
	blocks := results["content"].([]any)
	if results["role"] != "user" || len(blocks) != 2 {
		t.Fatalf("tool results = %v", results)
	}
	b0, b1 := blocks[0].(map[string]any), blocks[1].(map[string]any)
	if b0["type"] != "tool_result" || b0["tool_use_id"] != tc.ID || b0["is_error"] != nil || b1["is_error"] != true {
		t.Errorf("result blocks = %v %v", b0, b1)
	}
}

func TestAssistantWithoutProviderContent(t *testing.T) {
	s := newServer(t, reply{200, "structured.json", nil})
	c := newClient(t, s, nil, nil)
	req := userReq("q")
	req.Messages = append(req.Messages,
		llm.Message{Role: llm.RoleAssistant, Content: "calling", ToolCalls: []llm.ToolCall{{ID: "toolu_1", Name: "grep"}}},
		llm.Message{Role: llm.RoleTool, ToolCallID: "toolu_1", Content: "3 hits", Cache: true})
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.requests()[0].body["messages"].([]any)
	blocks := msgs[1].(map[string]any)["content"].([]any)
	if blocks[0].(map[string]any)["type"] != "text" || blocks[1].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("assistant blocks = %v", blocks)
	}
	if in := blocks[1].(map[string]any)["input"]; in == nil {
		t.Error("tool_use without input: the API requires an object")
	}
	if cc := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)["cache_control"]; cc == nil {
		t.Error("tool result breakpoint dropped")
	}
}

func TestStructuredOutput(t *testing.T) {
	s := newServer(t, reply{200, "structured.json", nil})
	c := newClient(t, s, nil, nil)
	req := userReq("Which callback implements instr()?")
	req.JSONSchema = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"file":{"type":"string"}},"required":["name","file"],"additionalProperties":false}`)
	req.Effort = "medium"
	r, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Name, File string }
	if err := json.Unmarshal([]byte(r.Content), &out); err != nil || out.Name != "instrFunc" {
		t.Fatalf("content %q: %v", r.Content, err)
	}
	if r.Usage != (llm.Usage{InputTokens: 230, OutputTokens: 40}) {
		t.Fatalf("usage = %+v", r.Usage)
	}
	oc := s.requests()[0].body["output_config"].(map[string]any)
	f := oc["format"].(map[string]any)
	if f["type"] != "json_schema" || f["schema"].(map[string]any)["additionalProperties"] != false || oc["effort"] != "medium" {
		t.Fatalf("output_config = %v", oc)
	}
}

func TestStopReasons(t *testing.T) {
	s := newServer(t, reply{200, "refusal.json", nil}, reply{200, "schema_failed.json", nil})
	c := newClient(t, s, nil, nil)
	r, err := c.Complete(context.Background(), userReq("x"))
	if err != nil || r.StopReason != llm.StopRefusal || r.StopDetail != "cyber" || r.Content != "" {
		t.Fatalf("refusal: %+v %v", r, err)
	}
	r, err = c.Complete(context.Background(), userReq("x"))
	if err != nil || r.StopReason != llm.StopSchemaFailed {
		t.Fatalf("schema failure: %+v %v", r, err)
	}
}

func TestRetriesThenSucceeds(t *testing.T) {
	s := newServer(t,
		reply{429, "error_rate_limit.json", map[string]string{"retry-after": "3"}},
		reply{529, "error_overloaded.json", nil},
		reply{500, "error_api.json", nil},
		reply{200, "structured.json", nil})
	var sleeps []time.Duration
	c := newClient(t, s, &sleeps, func(o *Options) { o.MaxRetries = 3 })
	r, err := c.Complete(context.Background(), userReq("x"))
	if err != nil || r.ID != "msg_01StrUctUreD0utPut" {
		t.Fatalf("%+v %v", r, err)
	}
	want := []time.Duration{3 * time.Second, time.Second, 2 * time.Second}
	if len(sleeps) != 3 || sleeps[0] != want[0] || sleeps[1] != want[1] || sleeps[2] != want[2] {
		t.Fatalf("sleeps = %v, want %v", sleeps, want)
	}
	if n := len(s.requests()); n != 4 {
		t.Fatalf("attempts = %d", n)
	}
}

func TestRetriesExhausted(t *testing.T) {
	s := newServer(t, reply{529, "error_overloaded.json", nil}, reply{529, "error_overloaded.json", nil}, reply{529, "error_overloaded.json", nil})
	var sleeps []time.Duration
	c := newClient(t, s, &sleeps, nil)
	_, err := c.Complete(context.Background(), userReq("x"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 529 || apiErr.Type != "overloaded_error" || apiErr.Attempts != 3 || apiErr.RequestID != "req_011CSHoverloadedExample" {
		t.Fatalf("err = %#v", err)
	}
	if errors.Is(err, llm.ErrNotSent) {
		t.Fatal("a request that reached the API must not be marked ErrNotSent")
	}
	if len(sleeps) != 2 {
		t.Fatalf("sleeps = %v", sleeps)
	}
}

func TestNoRetry(t *testing.T) {
	cases := []struct {
		name string
		rep  reply
	}{
		{"invalid request", reply{400, "error_invalid.json", nil}},
		{"spend cap", reply{429, "error_spend_cap.json", nil}},
		{"x-should-retry false", reply{500, "error_api.json", map[string]string{"x-should-retry": "false"}}},
		{"retry-after too long", reply{429, "error_rate_limit.json", map[string]string{"retry-after": "3600"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.rep, reply{200, "structured.json", nil})
			var sleeps []time.Duration
			c := newClient(t, s, &sleeps, nil)
			_, err := c.Complete(context.Background(), userReq("x"))
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.rep.status {
				t.Fatalf("err = %v", err)
			}
			if len(s.requests()) != 1 || len(sleeps) != 0 {
				t.Fatalf("retried: %d requests, sleeps %v", len(s.requests()), sleeps)
			}
		})
	}
	s := newServer(t, reply{400, "error_invalid.json", map[string]string{"x-should-retry": "true"}}, reply{200, "structured.json", nil})
	if _, err := newClient(t, s, nil, nil).Complete(context.Background(), userReq("x")); err != nil {
		t.Fatalf("x-should-retry true: %v", err)
	}
}

func TestSpendCapErrorCode(t *testing.T) {
	s := newServer(t, reply{429, "error_spend_cap.json", nil})
	_, err := newClient(t, s, nil, nil).Complete(context.Background(), userReq("x"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != "enforced_spend_limit_reached" || !strings.Contains(err.Error(), "enforced_spend_limit_reached") {
		t.Fatalf("err = %v", err)
	}
}

func TestContextCancellation(t *testing.T) {
	s := newServer(t, reply{200, "structured.json", nil})
	c := newClient(t, s, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Complete(ctx, userReq("x")); !errors.Is(err, context.Canceled) || !errors.Is(err, llm.ErrNotSent) {
		t.Fatalf("err = %v", err)
	}
	if len(s.requests()) != 0 {
		t.Fatal("a cancelled request was sent")
	}

	s = newServer(t, reply{529, "error_overloaded.json", nil}, reply{200, "structured.json", nil})
	ctx, cancel = context.WithCancel(context.Background())
	c = newClient(t, s, nil, func(o *Options) {
		o.Sleep = func(ctx context.Context, d time.Duration) error { cancel(); return ctx.Err() }
	})
	if _, err := c.Complete(ctx, userReq("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(s.requests()) != 1 {
		t.Fatalf("requests = %d", len(s.requests()))
	}

	block := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(block)
	c2, err := New(Options{APIKey: fakeKey, BaseURL: slow.URL, HTTPClient: slow.Client(), MaxRetries: 0})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c2.Complete(ctx, userReq("x")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestValidation(t *testing.T) {
	s := newServer(t)
	c := newClient(t, s, nil, nil)
	temp := userReq("x")
	temp.Temperature = new(0.2)
	many := userReq("x")
	many.System, many.CacheSystem = "s", true
	for range 4 {
		many.Messages = append(many.Messages, llm.Message{Role: llm.RoleAssistant, Content: "a", Cache: true}, llm.Message{Role: llm.RoleUser, Content: "u"})
	}
	bad := map[string]llm.Request{
		"no model":        {MaxTokens: 1, Messages: userReq("x").Messages},
		"no max tokens":   {Model: ModelOpus, Messages: userReq("x").Messages},
		"no messages":     {Model: ModelOpus, MaxTokens: 1},
		"empty user":      userReq(""),
		"temperature":     temp,
		"5 breakpoints":   many,
		"cache no system": {Model: ModelOpus, MaxTokens: 1, CacheSystem: true, Messages: userReq("x").Messages},
		"orphan result":   {Model: ModelOpus, MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleTool, Content: "r"}}},
		"bad role":        {Model: ModelOpus, MaxTokens: 1, Messages: []llm.Message{{Role: "system", Content: "r"}}},
	}
	for name, req := range bad {
		if _, err := c.Complete(context.Background(), req); err == nil || !errors.Is(err, llm.ErrNotSent) {
			t.Errorf("%s: err = %v, want an ErrNotSent error", name, err)
		}
	}
	if _, err := c.Complete(context.Background(), temp); !errors.Is(err, ErrTemperature) {
		t.Errorf("temperature: %v", err)
	}
	if n := len(s.requests()); n != 0 {
		t.Fatalf("%d invalid requests were sent", n)
	}
}

func TestLegacyVersionSendsTemperature(t *testing.T) {
	s := newServer(t, reply{200, "structured.json", nil})
	c := newClient(t, s, nil, func(o *Options) { o.APIVersion = LegacyAPIVersion })
	req := userReq("x")
	req.Temperature = new(0.0)
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got := s.requests()[0]
	if got.header.Get("anthropic-version") != LegacyAPIVersion || got.body["temperature"] != 0.0 {
		t.Fatalf("headers %v body %s", got.header, got.raw)
	}
}

func TestMalformedResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `not json`)
	}))
	defer srv.Close()
	c, _ := New(Options{APIKey: fakeKey, BaseURL: srv.URL, HTTPClient: srv.Client()})
	if _, err := c.Complete(context.Background(), userReq("x")); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Fatalf("err = %v", err)
	}
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = io.WriteString(w, "<html>413 Request Entity Too Large</html>")
	}))
	defer html.Close()
	c, _ = New(Options{APIKey: fakeKey, BaseURL: html.URL, HTTPClient: html.Client()})
	var apiErr *APIError
	if _, err := c.Complete(context.Background(), userReq("x")); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(apiErr.Message, "413") {
		t.Fatalf("err = %v", err)
	}
}

func TestRetryAfterHTTPDate(t *testing.T) {
	h := http.Header{}
	h.Set("retry-after", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
	d, ok := retryAfter(h)
	if !ok || d <= 0 || d > 3*time.Second {
		t.Fatalf("d = %v ok = %v", d, ok)
	}
	h.Set("retry-after", "soon")
	if _, ok := retryAfter(h); ok {
		t.Fatal("garbage parsed")
	}
}

func TestRecordThroughLLMStack(t *testing.T) {
	s := newServer(t, reply{200, "text_cached.json", nil})
	dir := t.TempDir()
	t.Setenv(EnvAPIKey, fakeKey)
	zero := 0
	rec, err := llm.New(llm.Options{
		ProviderName:   ProviderName,
		ProviderConfig: llm.ProviderConfig{BaseURL: s.srv.URL, MaxRetries: &zero},
		Mode:           llm.ModeRecord, CassetteDir: dir,
		CapUSD: 1, Prices: llm.AnthropicPrices(),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := userReq("Hello, world")
	r1, err := rec.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := (44*4.0 + 503*20.0 + 2051*5.0) / 1e6
	if d := rec.Spent() - want; d > 1e-12 || d < -1e-12 {
		t.Fatalf("spent = %v, want %v", rec.Spent(), want)
	}

	t.Setenv(EnvAPIKey, "")
	other, err := llm.New(llm.Options{ProviderName: ProviderName, Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 1, Prices: llm.AnthropicPrices()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Complete(context.Background(), req); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("replay on another host: err = %v, want a miss", err)
	}
	rep, err := llm.New(llm.Options{
		ProviderName: ProviderName, ProviderConfig: llm.ProviderConfig{BaseURL: s.srv.URL},
		Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 1, Prices: llm.AnthropicPrices(),
	})
	if err != nil {
		t.Fatalf("replay must not need a key: %v", err)
	}
	r2, err := rep.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Content != r1.Content || r2.Usage != r1.Usage || len(s.requests()) != 1 {
		t.Fatalf("replay = %+v, %d live requests", r2, len(s.requests()))
	}
	if m := r2.Meta; m == nil || !m.Replayed || m.Provider != ProviderName || m.Epoch != r1.Meta.Epoch || m.CassetteKey != r1.Meta.CassetteKey {
		t.Fatalf("replay meta = %+v, live meta = %+v", r2.Meta, r1.Meta)
	}
	k1, _ := llm.RequestKey(llm.Request{Model: ModelOpus, MaxTokens: 1, Messages: []llm.Message{req.Messages[0], assistant(r1)}})
	k2, _ := llm.RequestKey(llm.Request{Model: ModelOpus, MaxTokens: 1, Messages: []llm.Message{req.Messages[0], assistant(r2)}})
	if k1 != k2 {
		t.Fatal("provider content changes the cassette key after a round trip")
	}
}

func assistant(r llm.Response) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: r.Content, ToolCalls: r.ToolCalls, ProviderContent: r.ProviderContent}
}

func TestOverloadedFallsBackToNextModel(t *testing.T) {
	s := newServer(t, reply{status: 529, file: "error_overloaded.json"}, reply{status: 529, file: "error_overloaded.json"},
		reply{status: 200, file: "text_cached.json"})
	c := llm.Fallback(newClient(t, s, nil, func(o *Options) { o.MaxRetries = 1 }), []string{ModelHaiku})
	resp, err := c.Complete(context.Background(), userReq("hi"))
	if err != nil {
		t.Fatal(err)
	}
	var models []any
	for _, r := range s.requests() {
		models = append(models, r.body["model"])
	}
	if len(models) != 3 || models[0] != ModelOpus || models[1] != ModelOpus || models[2] != ModelHaiku {
		t.Fatalf("models sent %v", models)
	}
	if m := resp.Meta; m.RequestedModel != ModelOpus || m.FallbackModel != ModelHaiku || !m.ModelMismatch {
		t.Fatalf("meta %+v", m)
	}
}
