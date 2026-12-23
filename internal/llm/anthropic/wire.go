package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/krishhna24/kcook/internal/llm"
)

type cacheControl struct {
	Type string `json:"type"`
}

var ephemeral = &cacheControl{Type: "ephemeral"}

type textBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type toolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type toolResultBlock struct {
	Type         string        `json:"type"`
	ToolUseID    string        `json:"tool_use_id"`
	Content      string        `json:"content,omitempty"`
	IsError      bool          `json:"is_error,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type wireMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type wireTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type outputFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type outputConfig struct {
	Effort string        `json:"effort,omitempty"`
	Format *outputFormat `json:"format,omitempty"`
}

type wireRequest struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	System       any           `json:"system,omitempty"`
	Messages     []wireMessage `json:"messages"`
	Tools        []wireTool    `json:"tools,omitempty"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
	Temperature  *float64      `json:"temperature,omitempty"`
}

func (c *Client) encode(req llm.Request) ([]byte, error) {
	if req.Model == "" {
		return nil, errors.New("anthropic: Request.Model is required")
	}
	if req.MaxTokens <= 0 {
		return nil, errors.New("anthropic: Request.MaxTokens must be > 0")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("anthropic: Request.Messages is empty")
	}
	w := wireRequest{Model: req.Model, MaxTokens: req.MaxTokens}
	if req.Temperature != nil {
		if c.o.APIVersion != LegacyAPIVersion {
			return nil, ErrTemperature
		}
		w.Temperature = req.Temperature
	}

	breakpoints := 0
	if req.System != "" {
		if req.CacheSystem {
			w.System = []textBlock{{Type: "text", Text: req.System, CacheControl: ephemeral}}
			breakpoints++
		} else {
			w.System = req.System
		}
	} else if req.CacheSystem {
		return nil, errors.New("anthropic: CacheSystem is set but System is empty")
	}

	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		switch m.Role {
		case llm.RoleUser:
			if m.Content == "" {
				return nil, fmt.Errorf("anthropic: message %d: empty user message", i)
			}
			if m.Cache {
				breakpoints++
				w.Messages = append(w.Messages, wireMessage{Role: "user", Content: []any{textBlock{Type: "text", Text: m.Content, CacheControl: ephemeral}}})
			} else {
				w.Messages = append(w.Messages, wireMessage{Role: "user", Content: m.Content})
			}
		case llm.RoleAssistant:
			if m.Cache {
				breakpoints++
			}
			wm, err := assistantMessage(m, i)
			if err != nil {
				return nil, err
			}
			w.Messages = append(w.Messages, wm)
		case llm.RoleTool:
			var blocks []any
			for ; i < len(req.Messages) && req.Messages[i].Role == llm.RoleTool; i++ {
				t := req.Messages[i]
				if t.ToolCallID == "" {
					return nil, fmt.Errorf("anthropic: message %d: tool result without ToolCallID", i)
				}
				b := toolResultBlock{Type: "tool_result", ToolUseID: t.ToolCallID, Content: t.Content, IsError: t.IsError}
				if t.Cache {
					b.CacheControl = ephemeral
					breakpoints++
				}
				blocks = append(blocks, b)
			}
			i--
			w.Messages = append(w.Messages, wireMessage{Role: "user", Content: blocks})
		default:
			return nil, fmt.Errorf("anthropic: message %d: unknown role %q", i, m.Role)
		}
	}
	if breakpoints > maxBreakpoints {
		return nil, fmt.Errorf("anthropic: %d cache breakpoints, the API allows at most %d", breakpoints, maxBreakpoints)
	}

	for _, t := range req.Tools {
		schema := t.InputSchema
		if len(bytes.TrimSpace(schema)) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		w.Tools = append(w.Tools, wireTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	if len(req.JSONSchema) > 0 || req.Effort != "" {
		w.OutputConfig = &outputConfig{Effort: req.Effort}
		if len(req.JSONSchema) > 0 {
			w.OutputConfig.Format = &outputFormat{Type: "json_schema", Schema: req.JSONSchema}
		}
	}
	b, err := json.Marshal(w)
	if err != nil {
		return nil, fmt.Errorf("anthropic: encode request: %w", err)
	}
	return b, nil
}

func assistantMessage(m llm.Message, i int) (wireMessage, error) {
	if len(m.ProviderContent) > 0 {
		if !json.Valid(m.ProviderContent) {
			return wireMessage{}, fmt.Errorf("anthropic: message %d: provider_content is not valid JSON", i)
		}
		if m.Cache {
			return wireMessage{}, fmt.Errorf("anthropic: message %d: a cache breakpoint on replayed provider content is not supported", i)
		}
		return wireMessage{Role: "assistant", Content: m.ProviderContent}, nil
	}
	var blocks []any
	if m.Content != "" {
		blocks = append(blocks, textBlock{Type: "text", Text: m.Content})
	}
	for _, tc := range m.ToolCalls {
		in := tc.Input
		if len(bytes.TrimSpace(in)) == 0 {
			in = json.RawMessage(`{}`)
		}
		blocks = append(blocks, toolUseBlock{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: in})
	}
	if len(blocks) == 0 {
		return wireMessage{}, fmt.Errorf("anthropic: message %d: empty assistant message", i)
	}
	if m.Cache {
		switch b := blocks[len(blocks)-1].(type) {
		case textBlock:
			b.CacheControl = ephemeral
			blocks[len(blocks)-1] = b
		default:
			return wireMessage{}, fmt.Errorf("anthropic: message %d: put the cache breakpoint on a later message", i)
		}
	}
	return wireMessage{Role: "assistant", Content: blocks}, nil
}

type wireResponse struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	Model       string            `json:"model"`
	Content     []json.RawMessage `json:"content"`
	StopReason  string            `json:"stop_reason"`
	StopDetails *struct {
		Category    *string `json:"category"`
		Explanation *string `json:"explanation"`
	} `json:"stop_details"`
	Usage struct {
		InputTokens              int  `json:"input_tokens"`
		OutputTokens             int  `json:"output_tokens"`
		CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

func decode(raw []byte) (llm.Response, error) {
	var w wireResponse
	if err := json.Unmarshal(raw, &w); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: decode response: %w", err)
	}
	if w.Type != "" && w.Type != "message" {
		return llm.Response{}, fmt.Errorf("anthropic: unexpected response type %q", w.Type)
	}
	r := llm.Response{
		ID:         w.ID,
		Model:      w.Model,
		StopReason: llm.StopReason(w.StopReason),
		Usage: llm.Usage{
			InputTokens:  w.Usage.InputTokens,
			OutputTokens: w.Usage.OutputTokens,
		},
	}
	if v := w.Usage.CacheCreationInputTokens; v != nil {
		r.Usage.CacheWriteTokens = *v
	}
	if v := w.Usage.CacheReadInputTokens; v != nil {
		r.Usage.CacheReadTokens = *v
	}
	if d := w.StopDetails; d != nil && d.Category != nil {
		r.StopDetail = *d.Category
	}

	var texts []string
	for _, b := range w.Content {
		var head struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(b, &head); err != nil {
			return llm.Response{}, fmt.Errorf("anthropic: decode content block: %w", err)
		}
		switch head.Type {
		case "text":
			texts = append(texts, head.Text)
		case "tool_use":
			r.ToolCalls = append(r.ToolCalls, llm.ToolCall{ID: head.ID, Name: head.Name, Input: head.Input})
		}
	}
	r.Content = strings.Join(texts, "")
	if len(w.Content) > 0 {
		pc, err := json.Marshal(w.Content)
		if err != nil {
			return llm.Response{}, err
		}
		r.ProviderContent = pc
	}
	return r, nil
}
