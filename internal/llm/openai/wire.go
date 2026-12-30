package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/llm"
)

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function wireCallFunction `json:"function"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type jsonSchemaFormat struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type responseFormat struct {
	Type       string            `json:"type"`
	JSONSchema *jsonSchemaFormat `json:"json_schema,omitempty"`
}

type orReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type orProvider struct {
	AllowFallbacks    bool `json:"allow_fallbacks"`
	RequireParameters bool `json:"require_parameters"`
}

type wireRequest struct {
	Model               string            `json:"model"`
	Messages            []json.RawMessage `json:"messages"`
	MaxTokens           *int              `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int              `json:"max_completion_tokens,omitempty"`
	Temperature         *float64          `json:"temperature,omitempty"`
	Seed                *int              `json:"seed,omitempty"`
	Tools               []wireTool        `json:"tools,omitempty"`
	ResponseFormat      *responseFormat   `json:"response_format,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	Reasoning           *orReasoning      `json:"reasoning,omitempty"`
	Provider            *orProvider       `json:"provider,omitempty"`
}

const schemaInstruction = "\n\nReply with a single JSON object and nothing else (no prose, no code fence). It must match this JSON Schema:\n"

func (c *Client) encode(req llm.Request) ([]byte, *llm.Decoding, error) {
	p := c.o.Preset
	if req.Model == "" {
		return nil, nil, errors.New("openai: Request.Model is required (no default model)")
	}
	if req.MaxTokens <= 0 {
		return nil, nil, errors.New("openai: Request.MaxTokens must be > 0")
	}
	if len(req.Messages) == 0 {
		return nil, nil, errors.New("openai: Request.Messages is empty")
	}
	if p.OpenRouter && !c.o.AllowPaidModels && !strings.HasSuffix(req.Model, ":free") {
		return nil, nil, fmt.Errorf("%w: %q (pick a model ending in \":free\")", ErrPaidModel, req.Model)
	}
	effort := req.Effort
	if effort == "none" {
		for _, pre := range p.ReasoningAlwaysOn {
			if strings.HasPrefix(strings.TrimPrefix(req.Model, "models/"), pre) {
				return nil, nil, fmt.Errorf("%w: %s (the %s docs say so; use minimal or low)", ErrReasoningOff, req.Model, p.Name)
			}
		}
	}

	dec := &llm.Decoding{MaxTokens: req.MaxTokens, Tools: len(req.Tools)}
	w := wireRequest{Model: req.Model}
	mt := req.MaxTokens
	if p.MaxTokensField == "max_completion_tokens" {
		w.MaxCompletionTokens = &mt
	} else {
		w.MaxTokens = &mt
	}
	if req.Temperature != nil && p.Temperature {
		w.Temperature, dec.Temperature = req.Temperature, req.Temperature
	}
	if req.Seed != nil && p.Seed {
		w.Seed, dec.Seed = req.Seed, req.Seed
	}
	if effort != "" {
		switch p.Effort {
		case EffortReasoningEffort:
			if effort == "max" && p.Name != "local" {
				effort = "high"
			}
			w.ReasoningEffort, dec.Effort = effort, effort
		case EffortOpenRouter:
			if effort == "none" {
				f := false
				w.Reasoning = &orReasoning{Enabled: &f}
			} else {
				if effort == "max" {
					effort = "high"
				}
				w.Reasoning = &orReasoning{Effort: effort}
			}
			dec.Effort = effort
		}
	}
	if p.OpenRouter {
		w.Provider = &orProvider{AllowFallbacks: false, RequireParameters: true}
	}

	system := req.System
	if len(req.JSONSchema) > 0 {
		if !json.Valid(req.JSONSchema) {
			return nil, nil, errors.New("openai: Request.JSONSchema is not valid JSON")
		}
		if p.JSONSchema {
			w.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: &jsonSchemaFormat{Name: "reply", Schema: req.JSONSchema}}
			dec.JSONMode = "json_schema"
		} else {
			w.ResponseFormat = &responseFormat{Type: "json_object"}
			dec.JSONMode = "json_object"
			var compact bytes.Buffer
			if err := json.Compact(&compact, req.JSONSchema); err != nil {
				return nil, nil, err
			}
			system += schemaInstruction + compact.String()
			system = strings.TrimLeft(system, "\n")
		}
	}

	add := func(m any) error {
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		w.Messages = append(w.Messages, b)
		return nil
	}
	if system != "" {
		if err := add(wireMessage{Role: "system", Content: &system}); err != nil {
			return nil, nil, err
		}
	}
	for i, m := range req.Messages {
		switch m.Role {
		case llm.RoleUser:
			if m.Content == "" {
				return nil, nil, fmt.Errorf("openai: message %d: empty user message", i)
			}
			content := m.Content
			if err := add(wireMessage{Role: "user", Content: &content}); err != nil {
				return nil, nil, err
			}
		case llm.RoleAssistant:
			if len(m.ProviderContent) > 0 {
				var probe map[string]json.RawMessage
				if err := json.Unmarshal(m.ProviderContent, &probe); err != nil {
					return nil, nil, fmt.Errorf("openai: message %d: provider_content is not a JSON object", i)
				}
				w.Messages = append(w.Messages, append(json.RawMessage(nil), m.ProviderContent...))
				continue
			}
			wm := wireMessage{Role: "assistant"}
			if m.Content != "" {
				content := m.Content
				wm.Content = &content
			}
			for _, tc := range m.ToolCalls {
				args := strings.TrimSpace(string(tc.Input))
				if args == "" {
					args = "{}"
				}
				wm.ToolCalls = append(wm.ToolCalls, wireToolCall{ID: tc.ID, Type: "function", Function: wireCallFunction{Name: tc.Name, Arguments: args}})
			}
			if wm.Content == nil && len(wm.ToolCalls) == 0 {
				return nil, nil, fmt.Errorf("openai: message %d: empty assistant message", i)
			}
			if err := add(wm); err != nil {
				return nil, nil, err
			}
		case llm.RoleTool:
			if m.ToolCallID == "" {
				return nil, nil, fmt.Errorf("openai: message %d: tool result without ToolCallID", i)
			}
			content := m.Content
			if m.IsError {
				content = "ERROR: " + content
			}
			if err := add(wireMessage{Role: "tool", Content: &content, ToolCallID: m.ToolCallID}); err != nil {
				return nil, nil, err
			}
		default:
			return nil, nil, fmt.Errorf("openai: message %d: unknown role %q", i, m.Role)
		}
	}
	for _, t := range req.Tools {
		params := t.InputSchema
		if len(bytes.TrimSpace(params)) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		w.Tools = append(w.Tools, wireTool{Type: "function", Function: wireFunction{Name: t.Name, Description: t.Description, Parameters: params}})
	}
	b, err := json.Marshal(w)
	if err != nil {
		return nil, nil, fmt.Errorf("openai: encode request: %w", err)
	}
	return b, dec, nil
}

type wireResponse struct {
	ID       string `json:"id"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Choices  []struct {
		Message            json.RawMessage `json:"message"`
		FinishReason       *string         `json:"finish_reason"`
		NativeFinishReason string          `json:"native_finish_reason"`
		Error              json.RawMessage `json:"error"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens *int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error              json.RawMessage `json:"error"`
	OpenRouterMetadata *struct {
		Endpoints struct {
			Available []struct {
				Provider string `json:"provider"`
				Selected bool   `json:"selected"`
			} `json:"available"`
		} `json:"endpoints"`
	} `json:"openrouter_metadata"`
}

type wireReplyMessage struct {
	Content   json.RawMessage `json:"content"`
	Refusal   *string         `json:"refusal"`
	ToolCalls []wireToolCall  `json:"tool_calls"`
}

func errorInBody(w *wireResponse) (json.RawMessage, bool) {
	if len(bytes.TrimSpace(w.Error)) > 0 && string(bytes.TrimSpace(w.Error)) != "null" && len(w.Choices) == 0 {
		return w.Error, true
	}
	if len(w.Choices) > 0 {
		e := bytes.TrimSpace(w.Choices[0].Error)
		if len(e) > 0 && string(e) != "null" {
			return e, true
		}
	}
	return nil, false
}

func stopReason(fr string) llm.StopReason {
	switch fr {
	case "stop", "":
		return llm.StopEndTurn
	case "length":
		return llm.StopMaxTokens
	case "tool_calls", "function_call":
		return llm.StopToolUse
	case "content_filter":
		return llm.StopRefusal
	}
	return llm.StopReason(fr)
}

func decode(raw []byte) (r llm.Response, upstream, finish string, bodyErr json.RawMessage, err error) {
	var w wireResponse
	if err := json.Unmarshal(raw, &w); err != nil {
		return r, "", "", nil, fmt.Errorf("decode response: %w", err)
	}
	if e, ok := errorInBody(&w); ok {
		return r, "", "", e, nil
	}
	if len(w.Choices) == 0 {
		return r, "", "", nil, errors.New("response has no choices")
	}
	ch := w.Choices[0]
	r.ID, r.Model = w.ID, w.Model
	if ch.FinishReason != nil {
		finish = *ch.FinishReason
	}
	r.StopReason = stopReason(finish)
	if ch.NativeFinishReason != "" {
		r.StopDetail = ch.NativeFinishReason
	}
	upstream = w.Provider
	if m := w.OpenRouterMetadata; m != nil {
		for _, e := range m.Endpoints.Available {
			if e.Selected && e.Provider != "" {
				upstream = e.Provider
			}
		}
	}
	if u := w.Usage; u != nil {
		cached := 0
		if u.PromptTokensDetails != nil {
			cached = min(u.PromptTokensDetails.CachedTokens, u.PromptTokens)
		}
		r.Usage = llm.Usage{InputTokens: u.PromptTokens - cached, CacheReadTokens: cached, OutputTokens: u.CompletionTokens}
		if d := u.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
			r.Usage.ReasoningTokens = *d.ReasoningTokens
		}
	}

	var msg wireReplyMessage
	if len(ch.Message) > 0 {
		if err := json.Unmarshal(ch.Message, &msg); err != nil {
			return r, "", "", nil, fmt.Errorf("decode message: %w", err)
		}
		r.ProviderContent = append(json.RawMessage(nil), ch.Message...)
	}
	r.Content, err = contentText(msg.Content)
	if err != nil {
		return r, "", "", nil, err
	}
	if msg.Refusal != nil && *msg.Refusal != "" {
		r.StopReason, r.StopDetail = llm.StopRefusal, *msg.Refusal
	}
	for _, tc := range msg.ToolCalls {
		r.ToolCalls = append(r.ToolCalls, llm.ToolCall{ID: tc.ID, Name: tc.Function.Name, Input: toolInput(tc.Function.Arguments)})
	}
	if len(r.ToolCalls) > 0 && r.StopReason == llm.StopEndTurn {
		r.StopReason = llm.StopToolUse
	}
	return r, upstream, finish, nil, nil
}

func contentText(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("decode message content: %w", err)
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" || p.Type == "" {
			b.WriteString(p.Text)
		}
	}
	return b.String(), nil
}

func toolInput(args string) json.RawMessage {
	a := strings.TrimSpace(args)
	if a == "" {
		return json.RawMessage(`{}`)
	}
	if json.Valid([]byte(a)) {
		return json.RawMessage(a)
	}
	return json.RawMessage(strconv.Quote(a))
}
