package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type Error struct {
	Provider           string
	StatusCode         int
	Class              llm.ErrorClass
	Code, Type, Status string
	Message            string
	Upstream           string
	RetryAfter         time.Duration
	Attempts           int
	Err                error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "openai/%s:", e.Provider)
	if e.StatusCode != 0 {
		fmt.Fprintf(&b, " HTTP %d", e.StatusCode)
	}
	fmt.Fprintf(&b, " %s", e.Class)
	for _, s := range []string{e.Code, e.Type, e.Status} {
		if s != "" {
			fmt.Fprintf(&b, " (%s)", s)
		}
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.Err != nil {
		fmt.Fprintf(&b, ": %v", e.Err)
	}
	if e.Upstream != "" {
		fmt.Fprintf(&b, " [upstream %s]", e.Upstream)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, " [retry after %s]", e.RetryAfter.Round(time.Second))
	}
	if e.Attempts > 1 {
		fmt.Fprintf(&b, " after %d attempts", e.Attempts)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

func (e *Error) ErrorClass() llm.ErrorClass { return e.Class }

func (e *Error) Retries() int { return max(0, e.Attempts-1) }

func (e *Error) Overloaded() bool {
	return e.StatusCode == http.StatusServiceUnavailable || e.StatusCode == statusOverloaded
}

const statusOverloaded = 529

type wireError struct {
	Code     json.RawMessage `json:"code"`
	Message  string          `json:"message"`
	Type     string          `json:"type"`
	Status   string          `json:"status"`
	Metadata struct {
		ErrorType    string `json:"error_type"`
		ProviderName string `json:"provider_name"`
	} `json:"metadata"`
	Details []struct {
		Type       string `json:"@type"`
		RetryDelay string `json:"retryDelay"`
		Violations []struct {
			QuotaID string `json:"quotaId"`
		} `json:"violations"`
	} `json:"details"`
}

func (w *wireError) code() string {
	s := strings.TrimSpace(string(w.Code))
	if uq, err := strconv.Unquote(s); err == nil {
		return uq
	}
	if s == "null" {
		return ""
	}
	return s
}

func parseErrorBody(raw []byte) (w wireError, ok bool) {
	raw = bytes.TrimSpace(raw)
	var obj struct {
		Error  *wireError  `json:"error"`
		Errors []wireError `json:"errors"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Error != nil {
			return *obj.Error, true
		}
		if len(obj.Errors) > 0 {
			return obj.Errors[0], true
		}
	}
	var arr []struct {
		Error *wireError `json:"error"`
	}
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 && arr[0].Error != nil {
		return *arr[0].Error, true
	}
	return wireError{}, false
}

var quotaWords = []string{"per day", "per-day", "perday", "daily", "free-models-per-day", "quota exceeded for today"}

func newHTTPError(provider string, status int, raw []byte, wait, quotaWait time.Duration) *Error {
	e := &Error{Provider: provider, StatusCode: status}
	w, ok := parseErrorBody(raw)
	if ok {
		e.Code, e.Type, e.Status, e.Message = w.code(), w.Type, w.Status, w.Message
		if e.Type == "" {
			e.Type = w.Metadata.ErrorType
		}
		e.Upstream = w.Metadata.ProviderName
	} else {
		e.Message = strings.TrimSpace(string(raw[:min(len(raw), 300)]))
	}
	if wait > 0 {
		e.RetryAfter = wait
	}
	e.Class = classify(status, e, w, wait, quotaWait)
	return e
}

func classify(status int, e *Error, w wireError, wait, quotaWait time.Duration) llm.ErrorClass {
	switch status {
	case http.StatusTooManyRequests:
		if isQuota(e, w) || (quotaWait > 0 && wait > quotaWait) {
			return llm.ClassQuotaExhausted
		}
		return llm.ClassRateLimit
	case http.StatusUnauthorized, http.StatusForbidden:
		return llm.ClassAuth
	case http.StatusPaymentRequired:
		return llm.ClassPaymentRequired
	case http.StatusNotFound, http.StatusGone:
		return llm.ClassModelGone
	case http.StatusRequestTimeout:
		return llm.ClassServer
	}
	switch {
	case status >= 500:
		return llm.ClassServer
	case status >= 400:
		return llm.ClassBadRequest
	}
	return llm.ClassOther
}

func isQuota(e *Error, w wireError) bool {
	if e.Code == "quota_exceeded" || e.Type == "quota_exceeded" || e.Code == "4006" {
		return true
	}
	for _, d := range w.Details {
		for _, v := range d.Violations {
			if strings.Contains(strings.ToLower(v.QuotaID), "perday") {
				return true
			}
		}
	}
	msg := strings.ToLower(e.Message)
	for _, q := range quotaWords {
		if strings.Contains(msg, q) {
			return true
		}
	}
	return false
}

func retryDelay(w wireError) (time.Duration, bool) {
	for _, d := range w.Details {
		if d.RetryDelay != "" {
			if v, err := time.ParseDuration(d.RetryDelay); err == nil && v >= 0 {
				return v, true
			}
		}
	}
	return 0, false
}

func serverWait(h http.Header, raw []byte, now time.Time) (time.Duration, bool) {
	if v := strings.TrimSpace(h.Get("retry-after")); v != "" {
		if s, err := strconv.ParseFloat(v, 64); err == nil && s >= 0 && s < 1e7 {
			return time.Duration(s * float64(time.Second)), true
		}
		if t, err := http.ParseTime(v); err == nil {
			return max(0, t.Sub(now)), true
		}
	}
	if v := strings.TrimSpace(h.Get("x-ratelimit-reset")); v != "" {
		if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms > 0 {
			return max(0, time.UnixMilli(ms).Sub(now)), true
		}
	}
	if w, ok := parseErrorBody(raw); ok {
		return retryDelay(w)
	}
	return 0, false
}

var (
	ErrNoAPIKey     = errors.New("openai: no API key")
	ErrPaidModel    = errors.New("openai: model is not a free (\":free\") OpenRouter model")
	ErrReasoningOff = errors.New("openai: reasoning cannot be turned off for this model")
)
