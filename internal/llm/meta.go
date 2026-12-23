package llm

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

type attemptKey struct{}

func WithAttempt(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, attemptKey{}, max(0, n))
}

func AttemptFrom(ctx context.Context) int {
	n, _ := ctx.Value(attemptKey{}).(int)
	return n
}

type ErrorClass string

const (
	ClassNone            ErrorClass = ""
	ClassRateLimit       ErrorClass = "rate_limit"
	ClassQuotaExhausted  ErrorClass = "quota_exhausted"
	ClassAuth            ErrorClass = "auth"
	ClassPaymentRequired ErrorClass = "payment_required"
	ClassModelGone       ErrorClass = "model_gone"
	ClassBadRequest      ErrorClass = "bad_request"
	ClassServer          ErrorClass = "server"
	ClassNetwork         ErrorClass = "network"
	ClassInvalidResponse ErrorClass = "invalid_response"
	ClassCanceled        ErrorClass = "canceled"
	ClassBudget          ErrorClass = "budget"
	ClassOther           ErrorClass = "other"
)

func (c ErrorClass) IsTransient() bool {
	switch c {
	case ClassRateLimit, ClassServer, ClassNetwork:
		return true
	}
	return false
}

func ClassOf(err error) ErrorClass {
	if err == nil {
		return ClassNone
	}
	if c, ok := errors.AsType[interface {
		error
		ErrorClass() ErrorClass
	}](err); ok {
		return c.ErrorClass()
	}
	switch {
	case errors.Is(err, ErrBudgetExceeded):
		return ClassBudget
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ClassCanceled
	}
	return ClassOther
}

func RetriesOf(err error) int {
	if r, ok := errors.AsType[interface {
		error
		Retries() int
	}](err); ok {
		return r.Retries()
	}
	return 0
}

func IsOverloaded(err error) bool {
	o, ok := errors.AsType[interface {
		error
		Overloaded() bool
	}](err)
	return ok && o.Overloaded()
}

type Decoding struct {
	MaxTokens   int      `json:"max_tokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	Seed        *int     `json:"seed,omitempty"`
	Effort      string   `json:"effort,omitempty"`
	JSONMode    string   `json:"json_mode,omitempty"`
	Tools       int      `json:"tools,omitempty"`
}

type CallMeta struct {
	RequestedModel string     `json:"requested_model,omitempty"`
	ServedModel    string     `json:"served_model,omitempty"`
	FallbackModel  string     `json:"fallback_model,omitempty"`
	ModelMismatch  bool       `json:"model_mismatch,omitempty"`
	Provider       string     `json:"provider,omitempty"`
	BaseHost       string     `json:"base_host,omitempty"`
	Upstream       string     `json:"upstream,omitempty"`
	Decoding       *Decoding  `json:"decoding,omitempty"`
	FinishReason   string     `json:"finish_reason,omitempty"`
	ErrorClass     ErrorClass `json:"error_class,omitempty"`
	Retries        int        `json:"retries,omitempty"`
	LatencyMS      int64      `json:"latency_ms,omitempty"`
	Epoch          string     `json:"epoch,omitempty"`
	Attempt        int        `json:"attempt,omitempty"`
	CassetteKey    string     `json:"cassette_key,omitempty"`
	Replayed       bool       `json:"replayed,omitempty"`
}

func EpochOf(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func SameModel(requested, served string) bool {
	norm := func(s string) string {
		s = strings.TrimPrefix(strings.TrimSpace(s), "models/")
		return strings.TrimSuffix(s, ":free")
	}
	return norm(requested) == norm(served)
}

func HostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

func finishMeta(resp *Response, req Request, s Scope, key string, now time.Time, replayed bool) {
	m := cloneMeta(resp.Meta)
	if m.RequestedModel == "" {
		m.RequestedModel = req.Model
	}
	if m.ServedModel == "" {
		m.ServedModel = resp.Model
	}
	if m.Provider == "" {
		m.Provider = s.Provider
	}
	if m.BaseHost == "" {
		m.BaseHost = s.Host
	}
	if m.Epoch == "" && !replayed {
		m.Epoch = EpochOf(now)
	}
	m.Attempt, m.CassetteKey, m.Replayed = s.Attempt, key, replayed
	m.ModelMismatch = m.FallbackModel != "" || (m.ServedModel != "" && !SameModel(req.Model, m.ServedModel))
	resp.Meta = m
}

func cloneMeta(m *CallMeta) *CallMeta {
	if m == nil {
		return &CallMeta{}
	}
	c := *m
	return &c
}
