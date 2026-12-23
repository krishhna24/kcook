package llm

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type Client interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

type ClientFunc func(ctx context.Context, req Request) (Response, error)

func (f ClientFunc) Complete(ctx context.Context, req Request) (Response, error) { return f(ctx, req) }

func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type Message struct {
	Role            Role            `json:"role"`
	Content         string          `json:"content,omitempty"`
	ToolCalls       []ToolCall      `json:"tool_calls,omitempty"`
	ToolCallID      string          `json:"tool_call_id,omitempty"`
	IsError         bool            `json:"is_error,omitempty"`
	Cache           bool            `json:"cache,omitempty"`
	ProviderContent json.RawMessage `json:"provider_content,omitempty"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
}

type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input,omitempty"`
}

type Request struct {
	Model       string          `json:"model"`
	System      string          `json:"system,omitempty"`
	Messages    []Message       `json:"messages"`
	MaxTokens   int             `json:"max_tokens"`
	Temperature *float64        `json:"temperature,omitempty"`
	JSONSchema  json.RawMessage `json:"json_schema,omitempty"`
	Tools       []Tool          `json:"tools,omitempty"`

	CacheSystem bool   `json:"cache_system,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Seed        *int   `json:"seed,omitempty"`
}

type StopReason string

const (
	StopEndTurn       StopReason = "end_turn"
	StopMaxTokens     StopReason = "max_tokens"
	StopToolUse       StopReason = "tool_use"
	StopSequence      StopReason = "stop_sequence"
	StopPauseTurn     StopReason = "pause_turn"
	StopRefusal       StopReason = "refusal"
	StopContextWindow StopReason = "model_context_window_exceeded"
	StopSchemaFailed  StopReason = "schema_enforcement_failed"
)

type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int `json:"reasoning_tokens,omitempty"`
}

func (u Usage) Total() int {
	return u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

func (u Usage) Add(v Usage) Usage {
	return Usage{
		InputTokens:      u.InputTokens + v.InputTokens,
		OutputTokens:     u.OutputTokens + v.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens + v.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens + v.CacheWriteTokens,
		ReasoningTokens:  u.ReasoningTokens + v.ReasoningTokens,
	}
}

type Response struct {
	Model           string          `json:"model,omitempty"`
	Content         string          `json:"content"`
	ToolCalls       []ToolCall      `json:"tool_calls,omitempty"`
	StopReason      StopReason      `json:"stop_reason"`
	Usage           Usage           `json:"usage"`
	ID              string          `json:"id,omitempty"`
	StopDetail      string          `json:"stop_detail,omitempty"`
	ProviderContent json.RawMessage `json:"provider_content,omitempty"`
	Meta            *CallMeta       `json:"meta,omitempty"`
}

var ErrNotSent = errors.New("llm: request not sent to a provider")
