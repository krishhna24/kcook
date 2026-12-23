package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const (
	DefaultBaseURL   = "https://api.anthropic.com"
	APIVersion       = "2026-10-21"
	LegacyAPIVersion = "2023-06-01"
	messagesPath     = "/v1/messages"

	ProviderName = "anthropic"
	EnvAPIKey    = "ANTHROPIC_API_KEY"
	EnvBaseURL   = "ANTHROPIC_BASE_URL"

	maxBreakpoints = 4
	maxBody        = 64 << 20
)

const (
	ModelOpus   = "claude-opus-5-6"
	ModelSonnet = "claude-sonnet-5-6"
	ModelHaiku  = "claude-haiku-5-5"
)

func init() {
	llm.RegisterProvider(ProviderName, func(cfg llm.ProviderConfig) (llm.Client, error) {
		o := Options{BaseURL: cfg.BaseURL, MaxRetries: -1}
		if cfg.MaxRetries != nil {
			o.MaxRetries = *cfg.MaxRetries
		}
		return New(o)
	})
	llm.RegisterProviderInfo(ProviderName, llm.ProviderInfo{DefaultBaseURL: DefaultBaseURL, EnvKey: EnvAPIKey, LegacyV1: true})
}

var ErrNoAPIKey = errors.New("anthropic: no API key: set " + EnvAPIKey + " (needed only for live calls: --record, or no --replay; --replay needs none)")

var ErrTemperature = errors.New("anthropic: temperature is not accepted by API version " + APIVersion)

type Options struct {
	APIKey                 string
	BaseURL                string
	APIVersion             string
	HTTPClient             *http.Client
	MaxRetries             int
	MinBackoff, MaxBackoff time.Duration
	MaxRetryAfter          time.Duration
	Sleep                  func(ctx context.Context, d time.Duration) error
	Jitter                 func(time.Duration) time.Duration
}

type Client struct {
	o    Options
	base string
}

func New(o Options) (*Client, error) {
	if o.APIKey == "" {
		o.APIKey = os.Getenv(EnvAPIKey)
	}
	if strings.TrimSpace(o.APIKey) == "" {
		return nil, ErrNoAPIKey
	}
	if o.BaseURL == "" {
		o.BaseURL = os.Getenv(EnvBaseURL)
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	if o.APIVersion == "" {
		o.APIVersion = APIVersion
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 10 * time.Minute}
	}
	if o.MaxRetries < 0 {
		o.MaxRetries = 2
	}
	if o.MinBackoff <= 0 {
		o.MinBackoff = 500 * time.Millisecond
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = 8 * time.Second
	}
	if o.MaxRetryAfter <= 0 {
		o.MaxRetryAfter = 60 * time.Second
	}
	if o.Sleep == nil {
		o.Sleep = llm.Sleep
	}
	if o.Jitter == nil {
		o.Jitter = func(d time.Duration) time.Duration { return time.Duration(float64(d) * (0.75 + 0.25*rand.Float64())) }
	}
	return &Client{o: o, base: strings.TrimRight(o.BaseURL, "/")}, nil
}

type APIError struct {
	StatusCode int
	Type       string
	Message    string
	ErrorCode  string
	RequestID  string
	Attempts   int
}

func (e *APIError) ErrorClass() llm.ErrorClass {
	switch {
	case e.ErrorCode == "enforced_spend_limit_reached":
		return llm.ClassQuotaExhausted
	case e.StatusCode == http.StatusTooManyRequests:
		return llm.ClassRateLimit
	case e.StatusCode == http.StatusUnauthorized, e.StatusCode == http.StatusForbidden:
		return llm.ClassAuth
	case e.StatusCode == http.StatusPaymentRequired:
		return llm.ClassPaymentRequired
	case e.StatusCode == http.StatusNotFound, e.StatusCode == http.StatusGone:
		return llm.ClassModelGone
	case e.StatusCode == http.StatusRequestTimeout, e.StatusCode >= 500:
		return llm.ClassServer
	case e.StatusCode >= 400:
		return llm.ClassBadRequest
	}
	return llm.ClassOther
}

func (e *APIError) Retries() int { return max(0, e.Attempts-1) }

func (e *APIError) Overloaded() bool {
	return e.StatusCode == http.StatusServiceUnavailable || e.StatusCode == statusOverloaded || e.Type == "overloaded_error"
}

const statusOverloaded = 529

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "anthropic: HTTP %d", e.StatusCode)
	if e.Type != "" {
		fmt.Fprintf(&b, " %s", e.Type)
	}
	if e.ErrorCode != "" {
		fmt.Fprintf(&b, " (%s)", e.ErrorCode)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " [request %s]", e.RequestID)
	}
	if e.Attempts > 1 {
		fmt.Fprintf(&b, " after %d attempts", e.Attempts)
	}
	return b.String()
}

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	body, err := c.encode(req)
	if err != nil {
		return llm.Response{}, errors.Join(err, llm.ErrNotSent)
	}
	start := time.Now()
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			if attempt == 0 {
				err = errors.Join(err, llm.ErrNotSent)
			}
			return llm.Response{}, err
		}
		resp, wait, retry, err := c.do(ctx, body)
		if err == nil {
			resp.Meta = &llm.CallMeta{
				RequestedModel: req.Model, ServedModel: resp.Model, Provider: ProviderName, BaseHost: llm.HostOf(c.base),
				Decoding:     &llm.Decoding{MaxTokens: req.MaxTokens, Temperature: req.Temperature, Effort: req.Effort, JSONMode: jsonMode(req), Tools: len(req.Tools)},
				FinishReason: string(resp.StopReason), Retries: attempt, LatencyMS: time.Since(start).Milliseconds(),
				Epoch: llm.EpochOf(time.Now()),
			}
			return resp, nil
		}
		if apiErr, ok := errors.AsType[*APIError](err); ok {
			apiErr.Attempts = attempt + 1
		}
		if !retry || attempt >= c.o.MaxRetries || ctx.Err() != nil {
			return llm.Response{}, err
		}
		if wait < 0 {
			wait = c.o.Jitter(min(c.o.MaxBackoff, c.o.MinBackoff<<attempt))
		}
		if err := c.o.Sleep(ctx, wait); err != nil {
			return llm.Response{}, err
		}
	}
}

func jsonMode(req llm.Request) string {
	if len(req.JSONSchema) > 0 {
		return "json_schema"
	}
	return ""
}

func (c *Client) do(ctx context.Context, body []byte) (resp llm.Response, wait time.Duration, retry bool, err error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+messagesPath, bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, -1, false, errors.Join(err, llm.ErrNotSent)
	}
	hreq.Header.Set("x-api-key", c.o.APIKey)
	hreq.Header.Set("anthropic-version", c.o.APIVersion)
	hreq.Header.Set("content-type", "application/json")
	hreq.Header.Set("accept", "application/json")

	hresp, err := c.o.HTTPClient.Do(hreq)
	if err != nil {
		return llm.Response{}, -1, ctx.Err() == nil, fmt.Errorf("anthropic: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, maxBody))
	if err = errors.Join(err, hresp.Body.Close()); err != nil {
		return llm.Response{}, -1, ctx.Err() == nil, fmt.Errorf("anthropic: read response: %w", err)
	}
	if hresp.StatusCode/100 == 2 {
		r, err := decode(raw)
		return r, -1, false, err
	}

	apiErr := parseError(hresp, raw)
	wait, hasWait := retryAfter(hresp.Header)
	retry = retryable(hresp.StatusCode, apiErr.ErrorCode)
	switch strings.ToLower(hresp.Header.Get("x-should-retry")) {
	case "true":
		retry = true
	case "false":
		retry = false
	}
	if !hasWait {
		wait = -1
	} else if wait > c.o.MaxRetryAfter {
		retry = false
	}
	return llm.Response{}, wait, retry, apiErr
}

func retryable(status int, code string) bool {
	if code == "enforced_spend_limit_reached" {
		return false
	}
	switch {
	case status == http.StatusRequestTimeout, status == http.StatusConflict, status == http.StatusTooManyRequests:
		return true
	case status >= 500:
		return true
	}
	return false
}

func retryAfter(h http.Header) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("retry-after"))
	if v == "" {
		return 0, false
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil && s >= 0 && s < 1e6 {
		return time.Duration(s * float64(time.Second)), true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(0, time.Until(t)), true
	}
	return 0, false
}

func parseError(hresp *http.Response, raw []byte) *APIError {
	e := &APIError{StatusCode: hresp.StatusCode, RequestID: hresp.Header.Get("request-id")}
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Details struct {
				ErrorCode string `json:"error_code"`
			} `json:"details"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(raw, &body) == nil {
		e.Type, e.Message, e.ErrorCode = body.Error.Type, body.Error.Message, body.Error.Details.ErrorCode
		if body.RequestID != "" {
			e.RequestID = body.RequestID
		}
	} else {
		e.Message = strings.TrimSpace(string(raw[:min(len(raw), 200)]))
	}
	return e
}
