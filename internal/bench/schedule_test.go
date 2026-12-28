package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type classedErr struct {
	class llm.ErrorClass
	msg   string
}

func (e classedErr) Error() string              { return e.msg }
func (e classedErr) ErrorClass() llm.ErrorClass { return e.class }

type keyedClient struct {
	mu    sync.Mutex
	n     int
	calls []string
	fail  func(n int, key string) error
}

func (c *keyedClient) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	c.mu.Lock()
	c.n++
	n := c.n
	key := fmt.Sprintf("%s#%d", req.Messages[0].Content, llm.AttemptFrom(ctx))
	c.calls = append(c.calls, key)
	fail := c.fail
	c.mu.Unlock()
	if fail != nil {
		if err := fail(n, key); err != nil {
			return llm.Response{}, err
		}
	}
	content := "wrong " + key
	if (strings.HasPrefix(key, "e1#") || strings.HasPrefix(key, "h1#")) && llm.AttemptFrom(ctx)%2 == 0 {
		content = "PASS " + key
	}
	return llm.Response{
		Model: "served-model-001", Content: content, StopReason: llm.StopEndTurn,
		Usage: llm.Usage{InputTokens: 100, OutputTokens: 10},
	}, nil
}

type callAgent struct {
	name   string
	client llm.Client
	calls  func(t Task) int
}

func (a callAgent) Name() string { return a.name }

func (a callAgent) Run(ctx context.Context, t Task) (Attempt, error) {
	n := 1
	if a.calls != nil {
		n = a.calls(t)
	}
	var at Attempt
	for range n {
		resp, err := a.client.Complete(ctx, llm.Request{Model: "m", MaxTokens: 10, Messages: []llm.Message{{Role: llm.RoleUser, Content: t.ID}}})
		at.Tokens.Input += int64(resp.Usage.InputTokens)
		at.Tokens.Output += int64(resp.Usage.OutputTokens)
		if err != nil {
			return at, fmt.Errorf("llm: %w", err)
		}
		at.Patch = resp.Content
	}
	return at, nil
}

type noSleep struct {
	mu    sync.Mutex
	waits []time.Duration
}

func (s *noSleep) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.waits = append(s.waits, d)
	s.mu.Unlock()
	return ctx.Err()
}

func newTransport(inner llm.Client, s *noSleep) *Transport {
	return &Transport{Inner: inner, Sleep: s.sleep, Backoff: time.Second, MaxBackoff: 8 * time.Second}
}

func cells(recs []Record) []string {
	var out []string
	for _, r := range recs {
		out = append(out, fmt.Sprintf("%s/%s#%d", r.Agent, r.TaskID, r.AttemptIndex))
	}
	return out
}

func comparable(recs []Record) []Record {
	out := make([]Record, len(recs))
	for i, r := range recs {
		r.Attempt.WallTime = 0
		e := *r.Exec
		e.Started, e.Finished, e.Try = time.Time{}, time.Time{}, 0
		r.Exec = &e
		if r.LLM != nil {
			l := *r.LLM
			l.Epochs, l.Waited = nil, 0
			r.LLM = &l
		}
		out[i] = r
	}
	return out
}

type timeoutNetErr struct{}

func (timeoutNetErr) Error() string   { return "dial tcp: i/o timeout" }
func (timeoutNetErr) Timeout() bool   { return true }
func (timeoutNetErr) Temporary() bool { return true }

var _ net.Error = timeoutNetErr{}

func TestClassifyCallError(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		alive bool
		want  InfraKind
	}{
		{"nil", nil, true, ""},
		{"typed rate limit", classedErr{llm.ClassRateLimit, "429"}, true, InfraRateLimit},
		{"typed rate limit, daily", classedErr{llm.ClassRateLimit, "429 GenerateRequestsPerDayPerProjectPerModel"}, true, InfraQuota},
		{"typed quota", classedErr{llm.ClassQuotaExhausted, "quota"}, true, InfraQuota},
		{"typed server", classedErr{llm.ClassServer, "503"}, true, InfraUnavailable},
		{"typed network", classedErr{llm.ClassNetwork, "reset"}, true, InfraNetwork},
		{"typed model gone", classedErr{llm.ClassModelGone, "404"}, true, InfraFatal},
		{"typed auth", classedErr{llm.ClassAuth, "401"}, true, InfraFatal},
		{"typed bad request", classedErr{llm.ClassBadRequest, "400 context too long"}, true, ""},
		{"typed invalid response", classedErr{llm.ClassInvalidResponse, "bad json"}, true, InfraInvalidResponse},
		{"budget", fmt.Errorf("x: %w", llm.ErrBudgetExceeded), true, InfraBudget},
		{"daily cap", fmt.Errorf("x: %w", ErrDailyCap), true, InfraQuota},
		{"cassette miss", fmt.Errorf("x: %w", llm.ErrCassetteMiss), true, ""},
		{"fake exhausted", llm.ErrFakeExhausted, true, ""},
		{"text 429", errors.New("POST https://x: status 429 Too Many Requests"), true, InfraRateLimit},
		{"text resource exhausted per day", errors.New("RESOURCE_EXHAUSTED: quota metric GenerateRequestsPerDay"), true, InfraQuota},
		{"text 503", errors.New("anthropic: status 503 service unavailable"), true, InfraUnavailable},
		{"text overloaded", errors.New("overloaded_error"), true, InfraUnavailable},
		{"text reset", errors.New("read tcp: connection reset by peer"), true, InfraNetwork},
		{"net timeout", timeoutNetErr{}, true, InfraNetwork},
		{"call timeout", &callTimeoutError{d: time.Second, err: context.DeadlineExceeded}, true, InfraNetwork},
		{"http client timeout", fmt.Errorf("Post x: %w (Client.Timeout exceeded while awaiting headers)", context.DeadlineExceeded), true, InfraNetwork},
		{"bare deadline", context.DeadlineExceeded, true, ""},
		{"agent's own deadline", timeoutNetErr{}, false, InfraNetwork},
		{"agent's deadline, bare", context.DeadlineExceeded, false, ""},
		{"unknown", errors.New("model returned garbage"), true, ""},
	}
	for _, c := range cases {
		if got := ClassifyCallError(c.err, c.alive); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTransportRetriesRateLimitsWithoutCountingThem(t *testing.T) {
	inner := &keyedClient{fail: func(n int, _ string) error {
		if n <= 2 {
			return classedErr{llm.ClassRateLimit, "429 too many requests"}
		}
		return nil
	}}
	s := &noSleep{}
	tr := newTransport(inner, s)
	tr.RPM = 60
	r := &Runner{Validator: fakeValidator, Now: tickClock()}
	out, err := r.RunSchedule(context.Background(), []Agent{callAgent{name: "a", client: tr}}, fakeTasks[:1], ScheduleOptions{Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Executions) != 1 || len(out.Records) != 1 || out.Status != StatusComplete {
		t.Fatalf("executions %d records %d status %s", len(out.Executions), len(out.Records), out.Status)
	}
	rec := out.Records[0]
	if rec.Class != ClassPass {
		t.Errorf("class %s (%+v)", rec.Class, rec.LLM)
	}
	if l := rec.LLM; l.Calls != 1 || l.Requests != 3 || l.Retries != 2 || l.InfraErrors != 0 || l.Served() != "served-model-001" {
		t.Errorf("call stats %+v", l)
	}
	if len(inner.calls) != 3 || inner.calls[0] != inner.calls[2] {
		t.Errorf("requests %v", inner.calls)
	}
	var backoff []time.Duration
	for _, w := range s.waits {
		if w == time.Second || w == 2*time.Second {
			backoff = append(backoff, w)
		}
	}
	if len(backoff) < 2 {
		t.Errorf("waits %v", s.waits)
	}
}

func TestTransportPacingAndDailyCap(t *testing.T) {
	now := time.Date(2026, 12, 29, 23, 59, 0, 0, time.UTC)
	s := &noSleep{}
	tr := &Transport{Inner: &keyedClient{}, RPM: 6, MaxCallsPerDay: 3, SentToday: 1, Sleep: s.sleep, Now: func() time.Time { return now }}
	req := llm.Request{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleUser, Content: "e1"}}}
	for range 2 {
		if _, err := tr.Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.waits) != 1 || s.waits[0] != 10*time.Second {
		t.Errorf("waits %v", s.waits)
	}
	_, err := tr.Complete(context.Background(), req)
	if !errors.Is(err, ErrDailyCap) || !errors.Is(err, llm.ErrNotSent) || ClassifyCallError(err, true) != InfraQuota {
		t.Fatalf("third request (cap 3, 1 seeded): %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := tr.Complete(context.Background(), req); err != nil {
		t.Errorf("new day: %v", err)
	}
	if tr.Sent() != 1 {
		t.Errorf("sent today %d", tr.Sent())
	}
}

func TestTransportCallTimeoutIsInfra(t *testing.T) {
	slow := llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	})
	s := &noSleep{}
	tr := newTransport(slow, s)
	tr.CallTimeout, tr.MaxRetries = 5*time.Millisecond, 1
	ctx := withTally(context.Background(), &tally{})
	_, err := tr.Complete(ctx, llm.Request{Model: "m", MaxTokens: 1, Messages: []llm.Message{{Role: llm.RoleUser, Content: "x"}}})
	var ie *InfraError
	if !errors.As(err, &ie) || ie.Kind != InfraNetwork || ie.Attempts != 2 {
		t.Fatalf("got %v", err)
	}
	st := tallyFrom(ctx).snapshot()
	if st.Requests != 2 || st.Retries != 1 || st.InfraErrors != 1 {
		t.Errorf("stats %+v", st)
	}
}

func TestRoundRobinOrder(t *testing.T) {
	inner := &keyedClient{}
	tr := newTransport(inner, &noSleep{})
	agents := []Agent{callAgent{name: "a", client: tr}, callAgent{name: "b", client: tr}}
	run := func(shuffle bool, seed uint64) *ScheduleOutcome {
		out, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents, fakeTasks,
			ScheduleOptions{Attempts: 3, Shuffle: shuffle, Seed: seed})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := run(false, 1)
	got := cells(out.Executions)
	var want []string
	for j := range 3 {
		for _, tk := range fakeTasks {
			for _, a := range []string{"a", "b"} {
				want = append(want, fmt.Sprintf("%s/%s#%d", a, tk.ID, j))
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order\n got %v\nwant %v", got, want)
	}
	if inner.calls[0] != "e1#0" || inner.calls[len(inner.calls)-1] != "m1#2" {
		t.Errorf("calls %v", inner.calls)
	}

	s1, s2 := run(true, 7), run(true, 7)
	if !reflect.DeepEqual(cells(s1.Executions), cells(s2.Executions)) || !reflect.DeepEqual(s1.Order, s2.Order) {
		t.Error("shuffle is not deterministic")
	}
	last := 0
	for _, r := range s1.Executions {
		if r.AttemptIndex < last {
			t.Fatalf("attempt %d after %d", r.AttemptIndex, last)
		}
		last = r.AttemptIndex
	}
	differs := false
	for _, o := range s1.Order {
		if len(o) != len(fakeTasks) {
			t.Fatalf("round order %v", o)
		}
		if !reflect.DeepEqual(o, s1.Order[0]) {
			differs = true
		}
	}
	if !differs && reflect.DeepEqual(s1.Order[0], []string{"e1", "e2", "h1", "m1"}) {
		t.Error("shuffle never changed the order")
	}
	if !reflect.DeepEqual(cells(s1.Records), cells(s1.Executions)) {
		t.Error("records not in slot order")
	}
}

func TestInfraFailureIsRequeuedNotCounted(t *testing.T) {
	inner := &keyedClient{fail: func(n int, key string) error {
		if key == "e2#0" && n <= 4 {
			return errors.New("status 503 service unavailable")
		}
		return nil
	}}
	tr := newTransport(inner, &noSleep{})
	tr.MaxRetries = 2
	r := &Runner{Validator: fakeValidator, Now: tickClock()}
	out, err := r.RunSchedule(context.Background(), []Agent{callAgent{name: "a", client: tr}}, fakeTasks[:3], ScheduleOptions{Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a/e1#0", "a/e2#0", "a/h1#0", "a/e2#0", "a/e1#1", "a/e2#1", "a/h1#1"}
	if got := cells(out.Executions); !reflect.DeepEqual(got, want) {
		t.Errorf("executions %v, want %v", got, want)
	}
	if out.Executions[1].Class != ClassInfra || out.Executions[1].LLM.InfraKind != InfraUnavailable || out.Executions[1].Exec.Final {
		t.Errorf("first e2 try: %+v %+v", out.Executions[1].Class, out.Executions[1].LLM)
	}
	if len(out.Records) != 6 || out.Status != StatusComplete {
		t.Fatalf("%d records, status %s", len(out.Records), out.Status)
	}
	e2 := out.Records[1]
	if e2.TaskID != "e2" || e2.AttemptIndex != 0 || e2.Exec.Try != 2 || e2.Class != ClassModelFailure {
		t.Errorf("e2#0 settled as %+v %+v", e2.Exec, e2.Class)
	}
	h, err := ComputeHonesty(out.Executions, RunInfo{Agents: []string{"a"}, Tasks: []string{"e1", "e2", "h1"}, Attempts: 2}, StatsOptions{BootstrapSamples: 200})
	if err != nil {
		t.Fatal(err)
	}
	a := h.Conditions[0].Agents[0]
	if a.Planned != 6 || a.Graded != 6 || a.Executions != 7 || a.InfraExecutions != 1 || a.Missing != 0 {
		t.Errorf("honesty %+v", a)
	}
}

func TestNoRedrawAfterModelFailure(t *testing.T) {
	inner := &keyedClient{fail: func(n int, key string) error {
		if key == "e1#0" {
			return errors.New("the model replied with nonsense")
		}
		return nil
	}}
	out, err := (&Runner{Validator: fakeValidator}).RunSchedule(context.Background(),
		[]Agent{callAgent{name: "a", client: newTransport(inner, &noSleep{})}}, fakeTasks[:1], ScheduleOptions{Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Executions) != 1 || out.Records[0].Class != ClassModelFailure || len(inner.calls) != 1 {
		t.Errorf("executions %d, class %s, calls %v", len(out.Executions), out.Records[0].Class, inner.calls)
	}
}

func TestModelTimeoutAndInvalid(t *testing.T) {
	block := callAgent{name: "slow", client: llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	})}
	r := &Runner{Validator: fakeValidator, Timeout: 20 * time.Millisecond}
	out, err := r.RunSchedule(context.Background(), []Agent{block, scripted{name: "s", by: map[string]Attempt{"infra": {Patch: "INFRA"}}}},
		[]Task{{ID: "infra", Kind: KindMasked}, {ID: "panic", Kind: KindMasked}}, ScheduleOptions{Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Class{}
	for _, rec := range out.Records {
		got[rec.Agent+"/"+rec.TaskID] = rec.Class
	}
	want := map[string]Class{"slow/infra": ClassModelTimeout, "slow/panic": ClassModelTimeout, "s/infra": ClassInvalid, "s/panic": ClassInvalid}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("classes %v, want %v", got, want)
	}
}

func TestPausableClockExcludesWaits(t *testing.T) {
	ctx, clock, cancel := withPausableTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	resume := clock.pause()
	time.Sleep(80 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("budget ran out while paused")
	}
	resume()
	select {
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), errAgentWallTime) {
			t.Errorf("cause %v", context.Cause(ctx))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("budget never ran out after resume")
	}
}

func TestQuotaStopAndResume(t *testing.T) {
	agents := func(tr llm.Client) []Agent {
		return []Agent{callAgent{name: "a", client: tr}, callAgent{name: "b", client: tr, calls: func(t Task) int { return 2 }}}
	}
	opts := func() ScheduleOptions { return ScheduleOptions{Attempts: 3, Shuffle: true, Seed: 42} }

	ref, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents(newTransport(&keyedClient{}, &noSleep{})), fakeTasks, opts())
	if err != nil || ref.Status != StatusComplete {
		t.Fatalf("%v %s", err, ref.Status)
	}

	dir := t.TempDir()
	ledger := filepath.Join(dir, LedgerFile)
	sink := func(r Record) error { return AppendLedger(ledger, r) }

	inner := &keyedClient{fail: func(n int, _ string) error {
		if n >= 9 {
			return classedErr{llm.ClassQuotaExhausted, "429 RESOURCE_EXHAUSTED: GenerateRequestsPerDayPerProjectPerModel"}
		}
		return nil
	}}
	o := opts()
	o.Sink = sink
	s1, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents(newTransport(inner, &noSleep{})), fakeTasks, o)
	if err != nil {
		t.Fatal(err)
	}
	if s1.Status != StatusStoppedQuota || len(s1.Missing) == 0 || len(s1.Records) == 0 {
		t.Fatalf("session 1: status %q, %d records, %d missing", s1.Status, len(s1.Records), len(s1.Missing))
	}
	if inner.n != 9 {
		t.Errorf("session 1 sent %d requests after the quota error, want 9 (none retried)", inner.n)
	}

	l1, err := ReadLedger(ledger)
	if err != nil || len(l1) != len(s1.Executions) {
		t.Fatalf("ledger %d vs %d: %v", len(l1), len(s1.Executions), err)
	}
	tr2 := newTransport(&keyedClient{}, &noSleep{})
	tr2.MaxCallsPerDay, tr2.Now = 5, func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) }
	o = opts()
	o.Sink, o.Ledger = sink, l1
	s2, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents(tr2), fakeTasks, o)
	if err != nil || s2.Status != StatusStoppedQuota || !strings.Contains(s2.Detail, "max-calls-per-day") {
		t.Fatalf("session 2: %v %q %q", err, s2.Status, s2.Detail)
	}
	l2, _ := ReadLedger(ledger)
	o = opts()
	o.Sink, o.Ledger = sink, l2
	s3, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents(newTransport(&keyedClient{}, &noSleep{})), fakeTasks, o)
	if err != nil || s3.Status != StatusComplete {
		t.Fatalf("session 3: %v %s", err, s3.Status)
	}
	if got, want := comparable(s3.Records), comparable(ref.Records); !reflect.DeepEqual(got, want) {
		for i := range want {
			if i < len(got) && !reflect.DeepEqual(got[i], want[i]) {
				g, _ := json.Marshal(got[i])
				w, _ := json.Marshal(want[i])
				t.Errorf("record %d\n got %s\nwant %s", i, g, w)
				break
			}
		}
		t.Fatalf("resumed run differs from the uninterrupted one (%d vs %d records)", len(got), len(want))
	}
	l3, _ := ReadLedger(ledger)
	if len(l3) <= len(ref.Executions) || len(s3.Executions) != len(l3) {
		t.Errorf("ledger %d, reference %d, outcome %d", len(l3), len(ref.Executions), len(s3.Executions))
	}
	if n := SentOn(l3, "2026-12-30"); n != 0 {
		t.Errorf("SentOn = %d", n)
	}
}

func TestReadLedgerTornLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), LedgerFile)
	rec := Record{Agent: "a", TaskID: "e1", Class: ClassPass, Exec: &Exec{Final: true}}
	if err := AppendLedger(p, rec); err != nil {
		t.Fatal(err)
	}
	appendRaw := func(s string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(s)
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	appendRaw(`{"agent":"a","task_id":"e2","cla`)
	got, err := ReadLedger(p)
	if err != nil || len(got) != 1 {
		t.Fatalf("%d records, %v", len(got), err)
	}
	appendRaw("\n")
	if err := AppendLedger(p, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLedger(p); err == nil {
		t.Error("corrupt middle line accepted")
	}
}

type fileTree struct{}

func (fileTree) TaskFile(ctx context.Context, t Task) (TaskFile, error) {
	return TaskFile{Path: "src/func.c", Content: []byte("static FuncDef aBuiltinFunc[] = {\n};\n"), RegLine: 1}, nil
}

func TestDirectMatchedSampleCounts(t *testing.T) {
	peerCalls := map[string]int{"e1": 3, "e2": 1, "h1": 5}
	peerClient := &keyedClient{}
	var mu sync.Mutex
	var sampleIdx []string
	direct := llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		mu.Lock()
		if llm.AttemptFrom(ctx) < 1_000_000 {
			sampleIdx = append(sampleIdx, "plain attempt index")
		}
		sampleIdx = append(sampleIdx, fmt.Sprintf("%s@%d", req.Messages[0].Content[:8], llm.AttemptFrom(ctx)))
		mu.Unlock()
		s := llm.AttemptFrom(ctx) % 1000
		body := "WRONG"
		if strings.Contains(req.Messages[0].Content, "Task h1") && s == 1 {
			body = "PASS"
		}
		return llm.Response{
			Model: "served-model-001", Content: "```diff\n--- a/src/func.c\n+++ b/src/func.c\n@@ -1 +1 @@\n-x\n+" + body + "\n```",
			StopReason: llm.StopEndTurn, Usage: llm.Usage{InputTokens: 10, OutputTokens: 1},
		}, nil
	})
	var seen [][]string
	visible := ValidatorFunc(func(ctx context.Context, tk Task, a Attempt) (Verdict, error) {
		var sqls []string
		for _, c := range tk.Tests {
			sqls = append(sqls, c.SQL)
		}
		mu.Lock()
		seen = append(seen, sqls)
		mu.Unlock()
		return fakeValidator(ctx, tk, a)
	})
	tasks := []Task{
		{ID: "e1", Kind: KindMasked, Tests: []TestCase{{SQL: "v1"}, {SQL: "v2"}, {SQL: "held-out"}}},
		{ID: "e2", Kind: KindMasked, Tests: []TestCase{{SQL: "v1"}, {SQL: "v2"}, {SQL: "held-out"}}},
		{ID: "h1", Kind: KindMasked, Tests: []TestCase{{SQL: "v1"}, {SQL: "v2"}, {SQL: "held-out"}}},
	}
	tr := newTransport(direct, &noSleep{})
	dm := &DirectMatched{Direct: NewDirect(tr, "m", fileTree{}), Peer: "kcook", Visible: visible, VisibleCases: 2}
	peer := callAgent{name: "kcook", client: newTransport(peerClient, &noSleep{}), calls: func(t Task) int { return peerCalls[t.ID] }}

	if _, err := (&Runner{Validator: fakeValidator}).RunSchedule(context.Background(), []Agent{dm, peer}, tasks, ScheduleOptions{Attempts: 1}); err == nil {
		t.Error("direct-matched before its peer accepted")
	}
	out, err := (&Runner{Validator: fakeValidator}).RunSchedule(context.Background(), []Agent{peer, dm}, tasks, ScheduleOptions{Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Records {
		if r.Agent != "direct-matched" {
			continue
		}
		budget := peerCalls[r.TaskID]
		wantSamples, wantSel := budget, 0
		if r.TaskID == "h1" {
			wantSamples, wantSel = 2, 1
		}
		if r.Attempt.SampleBudget != budget || r.Attempt.Samples != wantSamples || r.Attempt.Selected != wantSel || r.LLM.Calls != wantSamples {
			t.Errorf("%s#%d: samples %d/%d selected %d calls %d; want %d/%d selected %d",
				r.TaskID, r.AttemptIndex, r.Attempt.Samples, r.Attempt.SampleBudget, r.Attempt.Selected, r.LLM.Calls, wantSamples, budget, wantSel)
		}
		if r.Attempt.Tokens.Input != int64(10*wantSamples) {
			t.Errorf("%s: tokens %d (all samples count)", r.TaskID, r.Attempt.Tokens.Input)
		}
		if r.TaskID == "h1" && r.Class != ClassPass {
			t.Errorf("h1 class %s", r.Class)
		}
	}
	for _, s := range seen {
		if len(s) != 2 || s[0] != "v1" || s[1] != "v2" {
			t.Fatalf("visible validator saw %v", s)
		}
	}
	idx := map[string]bool{}
	for _, i := range sampleIdx {
		if idx[i] || i == "plain attempt index" {
			t.Fatalf("sample index %s reused or plain (%v)", i, sampleIdx)
		}
		idx[i] = true
	}
	h, err := ComputeHonesty(out.Executions, RunInfo{Agents: []string{"kcook", "direct-matched"}, Tasks: []string{"e1", "e2", "h1"}, Attempts: 2}, StatsOptions{BootstrapSamples: 200})
	if err != nil {
		t.Fatal(err)
	}
	dmH := h.Conditions[0].Agents[1]
	if dmH.MeanSampleBudget == nil || *dmH.MeanSampleBudget != 3 || *dmH.MeanSamples != (3.0+1+2)/3 {
		t.Errorf("mean samples %v / %v", dmH.MeanSamples, dmH.MeanSampleBudget)
	}
}

func TestHonestyFieldsInStatsJSON(t *testing.T) {
	inner := &keyedClient{fail: func(n int, key string) error {
		if strings.HasPrefix(key, "m1#") && n%2 == 0 {
			return nil
		}
		return nil
	}}
	failing := llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		if req.Messages[0].Content == "m1" {
			return llm.Response{}, classedErr{llm.ClassServer, "503"}
		}
		return inner.Complete(ctx, req)
	})
	trA := newTransport(inner, &noSleep{})
	trB := newTransport(failing, &noSleep{})
	trB.MaxRetries = -1
	agents := []Agent{callAgent{name: "a", client: trA}, callAgent{name: "b", client: trB}}
	out, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(), agents, fakeTasks,
		ScheduleOptions{Attempts: 2, MaxRequeues: 1, MaxConsecutiveInfra: 100})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusIncomplete || len(out.Missing) != 2 {
		t.Fatalf("status %s, missing %v", out.Status, out.Missing)
	}
	info := RunInfo{
		Provider: "gemini", RequestedModel: "m", Tier: "free", Agents: []string{"a", "b"},
		Tasks: []string{"e1", "e2", "h1", "m1"}, Attempts: 2, Sessions: 1,
		ListPrices: llm.PriceTable{"m": {InputPerMTok: 1, OutputPerMTok: 10}}, ListPriceSource: "test list prices",
	}
	so := StatsOptions{Seed: 1, Baseline: "a", BootstrapSamples: 500}
	res, err := NewScheduledResults([]string{"masked"}, nil, out, info, so)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := res.Write(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := res.WriteStats(dir, so); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "stats.json"))
	var st struct {
		Comparisons []Comparison `json:"comparisons"`
		Honesty     struct {
			Run struct {
				Status         string     `json:"status"`
				Provider       string     `json:"provider"`
				RequestedModel string     `json:"requested_model"`
				Tier           string     `json:"tier"`
				Missing        []Cell     `json:"missing"`
				Order          [][]string `json:"order"`
			} `json:"run"`
			Conditions []struct {
				Condition struct {
					ServedModel string `json:"served_model"`
					FirstDay    string `json:"first_day"`
					LastDay     string `json:"last_day"`
				} `json:"condition"`
				Agents   []map[string]any `json:"agents"`
				Balanced bool             `json:"balanced"`
			} `json:"conditions"`
			Notes []string `json:"notes"`
		} `json:"honesty"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	h := st.Honesty
	if h.Run.Status != StatusIncomplete || h.Run.Provider != "gemini" || h.Run.RequestedModel != "m" || h.Run.Tier != "free" || len(h.Run.Missing) != 2 || len(h.Run.Order) != 2 {
		t.Errorf("run %+v", h.Run)
	}
	if len(h.Conditions) != 1 {
		t.Fatalf("%d conditions", len(h.Conditions))
	}
	c := h.Conditions[0]
	if c.Condition.ServedModel != "served-model-001" || c.Condition.FirstDay == "" || c.Condition.LastDay == "" {
		t.Errorf("condition %+v", c.Condition)
	}
	if c.Balanced {
		t.Error("missingness 0 vs 25% reported as balanced")
	}
	want := map[string]map[string]float64{
		"a": {"planned": 8, "started": 8, "completed": 8, "graded": 8, "executions": 8, "infra_executions": 0, "passed": 2},
		"b": {"planned": 8, "started": 8, "completed": 6, "graded": 6, "executions": 10, "infra_executions": 4, "passed": 2},
	}
	for _, ag := range c.Agents {
		name := ag["agent"].(string)
		for k, v := range want[name] {
			if ag[k].(float64) != v {
				t.Errorf("%s.%s = %v, want %v", name, k, ag[k], v)
			}
		}
		for _, k := range []string{
			"pass_rate", "pass_rate_ci", "sensitivity_pass_rate", "sensitivity_ci", "infra_failure_rate",
			"calls_per_solved", "tokens_per_solved", "billed_usd", "list_price_usd", "missing",
		} {
			if _, ok := ag[k]; !ok {
				t.Errorf("%s: no %s", name, k)
			}
		}
		if ag["billed_usd"].(float64) != 0 || ag["list_price_usd"].(float64) <= 0 {
			t.Errorf("%s: billed %v list %v", name, ag["billed_usd"], ag["list_price_usd"])
		}
	}
	b0 := c.Agents[1]
	if b0["sensitivity_pass_rate"].(float64) >= b0["pass_rate"].(float64) {
		t.Errorf("sensitivity %v not below graded pass rate %v", b0["sensitivity_pass_rate"], b0["pass_rate"])
	}
	if r := b0["infra_failure_rate"].(float64); r != 0.4 {
		t.Errorf("infra failure rate %v", r)
	}
	if len(st.Comparisons) != 1 {
		t.Errorf("%d comparisons", len(st.Comparisons))
	}
	notes := strings.Join(h.Notes, " ")
	if !strings.Contains(notes, "$0 billed") || !strings.Contains(notes, "unbalanced") {
		t.Errorf("notes %q", notes)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "stats.md"))
	for _, s := range []string{"Condition: gemini / requested `m` / served `served-model-001`", "Sensitivity (missing = fail)", "Status: **incomplete**", Disclaimer} {
		if !strings.Contains(string(md), s) {
			t.Errorf("stats.md lacks %q", s)
		}
	}
	rmd, _ := os.ReadFile(filepath.Join(dir, "results.md"))
	if !strings.Contains(string(rmd), "Infra-failure rate") {
		t.Error("results.md lacks the honesty section")
	}
}

func TestConditionsSplitByServedModel(t *testing.T) {
	var mu sync.Mutex
	n := 0
	swap := llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		mu.Lock()
		n++
		m := "model-v1"
		if n > 4 {
			m = "model-v2"
		}
		mu.Unlock()
		return llm.Response{Model: m, Content: "PASS", Meta: &llm.CallMeta{ServedModel: m, Epoch: "2026-12-2" + strconv.Itoa(n%3)}}, nil
	})
	out, err := (&Runner{Validator: fakeValidator, Now: tickClock()}).RunSchedule(context.Background(),
		[]Agent{NoOp{}, callAgent{name: "a", client: newTransport(swap, &noSleep{})}}, fakeTasks, ScheduleOptions{Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	h, err := ComputeHonesty(out.Executions, RunInfo{
		Provider: "p", RequestedModel: "model", Agents: []string{"noop", "a"},
		Tasks: []string{"e1", "e2", "h1", "m1"}, Attempts: 2,
	}, StatsOptions{BootstrapSamples: 200, Baseline: "noop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Conditions) != 2 || h.Conditions[0].Condition.ServedModel != "model-v1" || h.Conditions[1].Condition.ServedModel != "model-v2" {
		t.Fatalf("conditions %+v", h.Conditions)
	}
	for _, c := range h.Conditions {
		if c.Agents[1].Graded != 4 || c.Stats == nil || len(c.Stats.Comparisons) != 1 {
			t.Errorf("%s: graded %d", c.Condition.Key, c.Agents[1].Graded)
		}
	}
}
