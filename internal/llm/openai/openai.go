package openai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const (
	chatPath = "/chat/completions"
	maxBody  = 64 << 20
)

type Options struct {
	Preset                 Preset
	APIKey                 string
	BaseURL                string
	HTTPClient             *http.Client
	Timeout                time.Duration
	MaxRetries             int
	MinBackoff, MaxBackoff time.Duration
	MaxRetryAfter          time.Duration
	QuotaWait              time.Duration
	AllowPaidModels        bool
	Sleep                  func(ctx context.Context, d time.Duration) error
	Jitter                 func(time.Duration) time.Duration
	Now                    func() time.Time
}

type Client struct {
	o        Options
	endpoint string
	host     string
}

func New(o Options) (*Client, error) {
	p := o.Preset
	if p.Name == "" {
		return nil, errors.New("openai: Options.Preset is required")
	}
	if o.APIKey == "" && p.EnvKey != "" {
		o.APIKey = strings.TrimSpace(getenv(p.EnvKey))
	}
	if o.APIKey == "" && !p.KeyOptional {
		return nil, fmt.Errorf("%w for %s: set %s (needed only for live calls; --replay needs none)", ErrNoAPIKey, p.Name, p.EnvKey)
	}
	base := o.BaseURL
	if base == "" {
		var err error
		if base, err = expandBaseURL(p.BaseURL, getenv); err != nil {
			return nil, err
		}
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("openai: base URL %q must start with http:// or https://", base)
	}
	if o.Timeout <= 0 {
		o.Timeout = p.Timeout
	}
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Minute
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: o.Timeout}
	}
	if o.MaxRetries < 0 {
		o.MaxRetries = 2
	}
	if o.MinBackoff <= 0 {
		o.MinBackoff = time.Second
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = 30 * time.Second
	}
	if o.MaxRetryAfter <= 0 {
		o.MaxRetryAfter = 90 * time.Second
	}
	if o.QuotaWait <= 0 {
		o.QuotaWait = 10 * time.Minute
	}
	if o.Sleep == nil {
		o.Sleep = llm.Sleep
	}
	if o.Jitter == nil {
		o.Jitter = func(d time.Duration) time.Duration { return time.Duration(float64(d) * (0.75 + 0.25*rand.Float64())) }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	base = strings.TrimRight(base, "/")
	return &Client{o: o, endpoint: base + chatPath, host: llm.HostOf(base)}, nil
}

func (c *Client) Preset() Preset { return c.o.Preset }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	body, dec, err := c.encode(req)
	if err != nil {
		return llm.Response{}, errors.Join(err, llm.ErrNotSent)
	}
	start := c.o.Now()
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			if attempt == 0 {
				err = errors.Join(err, llm.ErrNotSent)
			}
			return llm.Response{}, err
		}
		resp, wait, retry, err := c.do(ctx, req, body)
		if err == nil {
			m := resp.Meta
			m.RequestedModel, m.ServedModel = req.Model, resp.Model
			m.ModelMismatch = resp.Model != "" && !llm.SameModel(req.Model, resp.Model)
			m.Provider, m.BaseHost, m.Decoding = c.o.Preset.Name, c.host, dec
			m.Retries, m.LatencyMS, m.Epoch = attempt, c.o.Now().Sub(start).Milliseconds(), llm.EpochOf(c.o.Now())
			return resp, nil
		}
		if e, ok := errors.AsType[*Error](err); ok {
			e.Attempts = attempt + 1
		}
		if ctx.Err() != nil {
			return llm.Response{}, ctx.Err()
		}
		if !retry || attempt >= c.o.MaxRetries {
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

func (c *Client) do(ctx context.Context, req llm.Request, body []byte) (resp llm.Response, wait time.Duration, retry bool, err error) {
	name := c.o.Preset.Name
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return resp, -1, false, errors.Join(err, llm.ErrNotSent)
	}
	hreq.Header.Set("content-type", "application/json")
	hreq.Header.Set("accept", "application/json")
	if c.o.APIKey != "" {
		hreq.Header.Set("authorization", "Bearer "+c.o.APIKey)
	}
	if c.o.Preset.OpenRouter {
		hreq.Header.Set("X-OpenRouter-Metadata", "enabled")
	}
	hresp, err := c.o.HTTPClient.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return resp, -1, false, ctx.Err()
		}
		return resp, -1, true, &Error{Provider: name, Class: llm.ClassNetwork, Err: err}
	}
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, maxBody))
	if err = errors.Join(err, hresp.Body.Close()); err != nil {
		if ctx.Err() != nil {
			return resp, -1, false, ctx.Err()
		}
		return resp, -1, true, &Error{Provider: name, StatusCode: hresp.StatusCode, Class: llm.ClassNetwork, Err: fmt.Errorf("read response: %w", err)}
	}

	if hresp.StatusCode/100 == 2 {
		r, upstream, finish, bodyErr, err := decode(raw)
		if err != nil {
			return resp, -1, false, &Error{Provider: name, StatusCode: hresp.StatusCode, Class: llm.ClassInvalidResponse, Err: err}
		}
		if bodyErr != nil {
			wrapped := append(append([]byte(`{"error":`), bodyErr...), '}')
			status := http.StatusBadGateway
			if w, ok := parseErrorBody(wrapped); ok {
				if n, err := strconv.Atoi(w.code()); err == nil && n >= 400 && n < 600 {
					status = n
				}
			}
			e := newHTTPError(name, status, wrapped, -1, c.o.QuotaWait)
			return resp, -1, e.Class.IsTransient(), e
		}
		r.Meta = &llm.CallMeta{Upstream: upstream, FinishReason: finish}
		c.checkSchema(req, &r)
		return r, -1, false, nil
	}

	w, hasWait := serverWait(hresp.Header, raw, c.o.Now())
	if !hasWait {
		w = -1
	}
	e := newHTTPError(name, hresp.StatusCode, raw, w, c.o.QuotaWait)
	switch hresp.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		retry = e.Class != llm.ClassQuotaExhausted
	}
	if strings.EqualFold(hresp.Header.Get("x-should-retry"), "false") {
		retry = false
	}
	if hasWait && w > c.o.MaxRetryAfter {
		retry = false
	}
	return resp, w, retry, e
}

func (c *Client) checkSchema(req llm.Request, r *llm.Response) {
	if len(req.JSONSchema) == 0 || r.StopReason == llm.StopMaxTokens || r.StopReason == llm.StopRefusal || len(r.ToolCalls) > 0 {
		return
	}
	content := stripFence(r.Content)
	if err := Validate(req.JSONSchema, []byte(content)); err != nil {
		r.StopReason, r.StopDetail = llm.StopSchemaFailed, err.Error()
		return
	}
	r.Content = content
}
