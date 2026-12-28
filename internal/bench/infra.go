package bench

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type Class string

const (
	ClassPass         Class = "pass"
	ClassModelFailure Class = "model_failure"
	ClassModelTimeout Class = "model_timeout"
	ClassInfra        Class = "infra_failure"
	ClassInvalid      Class = "invalid"
)

func (c Class) Graded() bool {
	return c == ClassPass || c == ClassModelFailure || c == ClassModelTimeout
}

func (c Class) Final() bool { return c != ClassInfra && c != "" }

type InfraKind string

const (
	InfraRateLimit       InfraKind = "rate_limit"
	InfraUnavailable     InfraKind = "unavailable"
	InfraNetwork         InfraKind = "network"
	InfraQuota           InfraKind = "quota"
	InfraBudget          InfraKind = "budget"
	InfraFatal           InfraKind = "fatal"
	InfraInvalidResponse InfraKind = "invalid_response"
)

func (k InfraKind) Retryable() bool {
	return k == InfraRateLimit || k == InfraUnavailable || k == InfraNetwork
}

func (k InfraKind) Stops() bool { return k == InfraQuota || k == InfraBudget || k == InfraFatal }

var ErrDailyCap = errors.New("bench: --max-calls-per-day reached")

type InfraError struct {
	Kind     InfraKind
	Attempts int
	Err      error
}

func (e *InfraError) Error() string {
	return fmt.Sprintf("infra failure (%s) after %d request(s): %v", e.Kind, e.Attempts, e.Err)
}

func (e *InfraError) Unwrap() error { return e.Err }

type retryAfterer interface{ RetryAfter() time.Duration }

func ClassifyCallError(err error, callerAlive bool) InfraKind {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDailyCap):
		return InfraQuota
	case errors.Is(err, llm.ErrCassetteMiss), errors.Is(err, llm.ErrFakeExhausted):
		return ""
	}
	if ie, ok := errors.AsType[*InfraError](err); ok {
		return ie.Kind
	}
	switch llm.ClassOf(err) {
	case llm.ClassRateLimit:
		if isDailyText(err.Error()) {
			return InfraQuota
		}
		return InfraRateLimit
	case llm.ClassQuotaExhausted:
		return InfraQuota
	case llm.ClassBudget:
		return InfraBudget
	case llm.ClassServer:
		return InfraUnavailable
	case llm.ClassNetwork:
		return InfraNetwork
	case llm.ClassInvalidResponse:
		return InfraInvalidResponse
	case llm.ClassAuth, llm.ClassPaymentRequired, llm.ClassModelGone:
		return InfraFatal
	case llm.ClassBadRequest:
		return ""
	}
	if !callerAlive && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		return ""
	}
	if _, ok := errors.AsType[*callTimeoutError](err); ok {
		return InfraNetwork
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		if classifyText(err.Error()) == InfraNetwork {
			return InfraNetwork
		}
		return ""
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return InfraNetwork
	}
	return classifyText(err.Error())
}

func isDailyText(s string) bool {
	s = strings.ToLower(s)
	for _, p := range []string{"perday", "per day", "per_day", "daily", "insufficient_quota", "exceeded your current quota", "quota exceeded for the day"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func classifyText(s string) InfraKind {
	l := strings.ToLower(s)
	has := func(ps ...string) bool {
		for _, p := range ps {
			if strings.Contains(l, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("429", "too many requests", "rate limit", "rate_limit", "ratelimit", "resource_exhausted", "resource exhausted", "quota"):
		if isDailyText(l) {
			return InfraQuota
		}
		return InfraRateLimit
	case has(" 500 ", "status 500", "500 internal", " 502", " 503", " 504", " 529", "status 502", "status 503", "status 504",
		"bad gateway", "service unavailable", "gateway timeout", "overloaded", "temporarily unavailable", "server_error", "internal server error"):
		return InfraUnavailable
	case has("connection reset", "connection refused", "broken pipe", "unexpected eof", "no such host", "tls handshake",
		"i/o timeout", "timed out", "timeout awaiting", "client.timeout exceeded", "server closed idle connection", "http2: "):
		return InfraNetwork
	}
	return ""
}

type CallStats struct {
	Calls           int            `json:"calls"`
	Requests        int            `json:"requests"`
	Retries         int            `json:"retries"`
	InfraErrors     int            `json:"infra_errors"`
	InfraKind       InfraKind      `json:"infra_kind,omitempty"`
	InfraErr        string         `json:"infra_err,omitempty"`
	ServedModels    map[string]int `json:"served_models,omitempty"`
	Upstreams       map[string]int `json:"upstreams,omitempty"`
	Epochs          map[string]int `json:"epochs,omitempty"`
	Replayed        int            `json:"replayed,omitempty"`
	ProviderRetries int            `json:"provider_retries,omitempty"`
	Waited          time.Duration  `json:"waited_ns,omitempty"`
}

func (s *CallStats) Served() string {
	if s == nil {
		return ""
	}
	best, n := "", 0
	for _, m := range slices.Sorted(maps.Keys(s.ServedModels)) {
		if s.ServedModels[m] > n {
			best, n = m, s.ServedModels[m]
		}
	}
	return best
}

type tally struct {
	mu    sync.Mutex
	st    CallStats
	clock *pausableClock
}

type tallyKey struct{}

func withTally(ctx context.Context, t *tally) context.Context {
	return context.WithValue(ctx, tallyKey{}, t)
}

func tallyFrom(ctx context.Context) *tally {
	t, _ := ctx.Value(tallyKey{}).(*tally)
	return t
}

func (t *tally) update(fn func(*CallStats)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	fn(&t.st)
}

func (t *tally) snapshot() CallStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.st
	s.ServedModels = copyCounts(s.ServedModels)
	s.Upstreams = copyCounts(s.Upstreams)
	s.Epochs = copyCounts(s.Epochs)
	return s
}

func copyCounts(m map[string]int) map[string]int {
	if m == nil {
		return nil
	}
	c := make(map[string]int, len(m))
	maps.Copy(c, m)
	return c
}

func bump(m *map[string]int, k string) {
	if k == "" {
		return
	}
	if *m == nil {
		*m = map[string]int{}
	}
	(*m)[k]++
}

func (t *tally) pause() func() {
	if t == nil || t.clock == nil {
		return func() {}
	}
	return t.clock.pause()
}

type Transport struct {
	Inner               llm.Client
	RPM                 float64
	MaxCallsPerDay      int
	SentToday           int
	CallTimeout         time.Duration
	MaxRetries          int
	Backoff, MaxBackoff time.Duration
	Now                 func() time.Time
	Sleep               func(ctx context.Context, d time.Duration) error

	mu     sync.Mutex
	next   time.Time
	day    string
	sent   int
	seeded bool
}

const (
	DefaultMaxRetries = 4
	DefaultBackoff    = 5 * time.Second
	DefaultMaxBackoff = 2 * time.Minute
)

func SleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (tr *Transport) now() time.Time {
	if tr.Now != nil {
		return tr.Now()
	}
	return time.Now()
}

func (tr *Transport) sleep(ctx context.Context, d time.Duration) error {
	if tr.Sleep != nil {
		return tr.Sleep(ctx, d)
	}
	return SleepContext(ctx, d)
}

func (tr *Transport) Sent() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.rollDay()
	return tr.sent
}

func (tr *Transport) rollDay() {
	d := tr.now().UTC().Format("2006-01-02")
	if !tr.seeded {
		tr.seeded, tr.day, tr.sent = true, d, tr.SentToday
		return
	}
	if d != tr.day {
		tr.day, tr.sent = d, 0
	}
}

func (tr *Transport) admit() (time.Duration, error) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.rollDay()
	if tr.MaxCallsPerDay > 0 && tr.sent >= tr.MaxCallsPerDay {
		return 0, fmt.Errorf("%w (%d requests sent on %s UTC): %w", ErrDailyCap, tr.sent, tr.day, llm.ErrNotSent)
	}
	tr.sent++
	var wait time.Duration
	if tr.RPM > 0 {
		now := tr.now()
		start := now
		if tr.next.After(now) {
			start = tr.next
			wait = tr.next.Sub(now)
		}
		tr.next = start.Add(time.Duration(float64(time.Minute) / tr.RPM))
	}
	return wait, nil
}

func (tr *Transport) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	t := tallyFrom(ctx)
	t.update(func(s *CallStats) { s.Calls++ })
	retries := tr.MaxRetries
	if retries == 0 {
		retries = DefaultMaxRetries
	}
	retries = max(retries, 0)
	backoff := tr.Backoff
	if backoff <= 0 {
		backoff = DefaultBackoff
	}
	maxBackoff := tr.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	for try := 0; ; try++ {
		wait, err := tr.admit()
		if err != nil {
			ie := &InfraError{Kind: InfraQuota, Attempts: try, Err: err}
			tr.recordInfra(t, ie)
			return llm.Response{}, ie
		}
		if wait > 0 {
			resume := t.pause()
			err := tr.sleep(ctx, wait)
			resume()
			t.update(func(s *CallStats) { s.Waited += wait })
			if err != nil {
				return llm.Response{}, errors.Join(err, llm.ErrNotSent)
			}
		}
		t.update(func(s *CallStats) {
			s.Requests++
			if try > 0 {
				s.Retries++
			}
		})
		resp, err := tr.send(ctx, req)
		t.update(func(s *CallStats) { s.ProviderRetries += llm.RetriesOf(err) })
		if err == nil {
			served, epoch := resp.Model, ""
			t.update(func(s *CallStats) {
				if m := resp.Meta; m != nil {
					if m.ServedModel != "" {
						served = m.ServedModel
					}
					epoch = m.Epoch
					bump(&s.Upstreams, m.Upstream)
					s.ProviderRetries += m.Retries
					if m.Replayed {
						s.Replayed++
					}
				}
				if epoch == "" {
					epoch = llm.EpochOf(tr.now())
				}
				bump(&s.ServedModels, served)
				bump(&s.Epochs, epoch)
			})
			return resp, nil
		}
		kind := ClassifyCallError(err, ctx.Err() == nil)
		if kind == "" {
			return resp, err
		}
		if !kind.Retryable() || try >= retries {
			ie := &InfraError{Kind: kind, Attempts: try + 1, Err: err}
			tr.recordInfra(t, ie)
			return resp, ie
		}
		d := backoff << try
		if d > maxBackoff || d <= 0 {
			d = maxBackoff
		}
		var ra retryAfterer
		if errors.As(err, &ra) && ra.RetryAfter() > d {
			d = min(ra.RetryAfter(), 2*maxBackoff)
		}
		resume := t.pause()
		serr := tr.sleep(ctx, d)
		resume()
		t.update(func(s *CallStats) { s.Waited += d })
		if serr != nil {
			return resp, errors.Join(err, serr)
		}
	}
}

func (tr *Transport) send(ctx context.Context, req llm.Request) (llm.Response, error) {
	if tr.CallTimeout <= 0 {
		return tr.Inner.Complete(ctx, req)
	}
	cctx, cancel := context.WithTimeout(ctx, tr.CallTimeout)
	defer cancel()
	resp, err := tr.Inner.Complete(cctx, req)
	if err != nil && ctx.Err() == nil && cctx.Err() != nil {
		err = &callTimeoutError{d: tr.CallTimeout, err: err}
	}
	return resp, err
}

type callTimeoutError struct {
	d   time.Duration
	err error
}

func (e *callTimeoutError) Error() string {
	return fmt.Sprintf("--call-timeout %s exceeded: %v", e.d, e.err)
}

func (e *callTimeoutError) Unwrap() error { return e.err }

func (tr *Transport) recordInfra(t *tally, ie *InfraError) {
	t.update(func(s *CallStats) {
		s.InfraErrors++
		if s.InfraKind == "" || ie.Kind.Stops() {
			s.InfraKind, s.InfraErr = ie.Kind, ie.Error()
		}
	})
}

var errAgentWallTime = errors.New("bench: agent wall-time budget exhausted")

type pausableClock struct {
	mu        sync.Mutex
	remaining time.Duration
	since     time.Time
	paused    int
	timer     *time.Timer
	cancel    context.CancelCauseFunc
	done      bool
}

func withPausableTimeout(ctx context.Context, budget time.Duration) (context.Context, *pausableClock, func()) {
	cctx, cancel := context.WithCancelCause(ctx)
	c := &pausableClock{remaining: budget, since: time.Now(), cancel: cancel}
	c.timer = time.AfterFunc(budget, c.fire)
	return cctx, c, func() {
		c.mu.Lock()
		c.done = true
		c.timer.Stop()
		c.mu.Unlock()
		cancel(context.Canceled)
	}
}

func (c *pausableClock) fire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done || c.paused > 0 {
		return
	}
	c.done = true
	c.cancel(errAgentWallTime)
}

func (c *pausableClock) pause() func() {
	c.mu.Lock()
	if c.paused == 0 && !c.done {
		c.timer.Stop()
		c.remaining -= time.Since(c.since)
	}
	c.paused++
	c.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.paused--
			if c.paused == 0 && !c.done {
				c.since = time.Now()
				if c.remaining <= 0 {
					c.done = true
					c.cancel(errAgentWallTime)
					return
				}
				c.timer.Reset(c.remaining)
			}
		})
	}
}
