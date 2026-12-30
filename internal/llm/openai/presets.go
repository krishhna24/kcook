package openai

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type EffortStyle int

const (
	EffortNone EffortStyle = iota
	EffortReasoningEffort
	EffortOpenRouter
)

type Preset struct {
	Name              string
	BaseURL           string
	EnvKey            string
	KeyOptional       bool
	MaxTokensField    string
	JSONSchema        bool
	Temperature, Seed bool
	Effort            EffortStyle
	ReasoningAlwaysOn []string
	OpenRouter        bool
	Timeout           time.Duration
	Docs              []string
	Verified          string
}

const verified = "2026-12-29"

const (
	EnvGeminiKey     = "GEMINI_API_KEY"
	EnvOpenRouterKey = "OPENROUTER_API_KEY"
	EnvCloudflareKey = "CLOUDFLARE_API_TOKEN"
	EnvCloudflareAcc = "CLOUDFLARE_ACCOUNT_ID"
	EnvLocalKey      = "LLAMA_API_KEY"
)

var presets = map[string]Preset{
	"gemini": {
		Name: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai/",
		EnvKey: EnvGeminiKey, MaxTokensField: "max_tokens", JSONSchema: true, Temperature: true,
		Effort: EffortReasoningEffort, ReasoningAlwaysOn: []string{"gemini-3", "gemini-4"},
		Timeout: 5 * time.Minute, Verified: verified,
		Docs: []string{
			"https://aistudio.google.com/docs/openai", "https://aistudio.google.com/docs/api-errors",
			"https://aistudio.google.com/docs/rate-limits", "https://aistudio.google.com/docs/pricing",
		},
	},
	"openrouter": {
		Name: "openrouter", BaseURL: "https://openrouter.ai/api/v1", EnvKey: EnvOpenRouterKey,
		MaxTokensField: "max_completion_tokens", JSONSchema: true, Temperature: true, Seed: true,
		Effort: EffortOpenRouter, OpenRouter: true, Timeout: 5 * time.Minute, Verified: verified,
		Docs: []string{
			"https://openrouter.ai/docs/api-reference/chat-completion", "https://openrouter.ai/docs/features/provider-routing",
			"https://openrouter.ai/docs/guides/features/router-metadata", "https://openrouter.ai/docs/api-reference/errors",
			"https://openrouter.ai/docs/api-reference/limits",
		},
	},
	"cloudflare": {
		Name: "cloudflare", BaseURL: "https://api.cloudflare.com/client/v4/accounts/{" + EnvCloudflareAcc + "}/ai/v1",
		EnvKey: EnvCloudflareKey, MaxTokensField: "max_tokens", Temperature: true,
		Effort: EffortReasoningEffort, Timeout: 5 * time.Minute, Verified: verified,
		Docs: []string{
			"https://developers.cloudflare.com/workers-ai/configuration/open-ai-compatibility/",
			"https://developers.cloudflare.com/workers-ai/platform/pricing/", "https://developers.cloudflare.com/workers-ai/platform/limits/",
		},
	},
	"local": {
		Name: "local", BaseURL: "http://127.0.0.1:9931/v1", EnvKey: EnvLocalKey, KeyOptional: true,
		MaxTokensField: "max_tokens", JSONSchema: true, Temperature: true, Seed: true,
		Effort: EffortReasoningEffort, Timeout: 30 * time.Minute, Verified: verified,
		Docs: []string{"https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md"},
	},
}

func Presets() []string {
	return slices.Sorted(maps.Keys(presets))
}

func IsPreset(name string) bool { _, ok := presets[name]; return ok }

var placeholder = regexp.MustCompile(`\{([A-Z0-9_]+)\}`)

func expandBaseURL(base string, getenv func(string) string) (string, error) {
	var missing []string
	out := placeholder.ReplaceAllStringFunc(base, func(m string) string {
		v := strings.TrimSpace(getenv(m[1 : len(m)-1]))
		if v == "" {
			missing = append(missing, m[1:len(m)-1])
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("openai: base URL %s needs %s set", base, strings.Join(missing, ", "))
	}
	return out, nil
}

func init() {
	for _, name := range Presets() {
		p := presets[name]
		llm.RegisterProvider(name, func(cfg llm.ProviderConfig) (llm.Client, error) {
			o := Options{Preset: p, BaseURL: cfg.BaseURL, MaxRetries: -1, Timeout: cfg.Timeout, AllowPaidModels: cfg.AllowPaidModels}
			if cfg.MaxRetries != nil {
				o.MaxRetries = *cfg.MaxRetries
			}
			return New(o)
		})
		var extra []string
		for _, m := range placeholder.FindAllStringSubmatch(p.BaseURL, -1) {
			extra = append(extra, m[1])
		}
		llm.RegisterProviderInfo(name, llm.ProviderInfo{
			DefaultBaseURL: p.BaseURL, EnvKey: p.EnvKey, ExtraEnv: extra,
			KeyOptional: p.KeyOptional, Free: true,
		})
	}
}

var getenv = os.Getenv
