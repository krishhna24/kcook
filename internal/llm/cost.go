package llm

import "fmt"

type Price struct {
	InputPerMTok      float64 `json:"input_per_mtok"`
	OutputPerMTok     float64 `json:"output_per_mtok"`
	CacheReadPerMTok  float64 `json:"cache_read_per_mtok,omitempty"`
	CacheWritePerMTok float64 `json:"cache_write_per_mtok,omitempty"`
	LongContextAbove  int     `json:"long_context_above,omitempty"`
	LongContext       *Price  `json:"long_context,omitempty"`
}

func (p Price) forPrompt(n int) Price {
	if p.LongContext != nil && p.LongContextAbove > 0 && n > p.LongContextAbove {
		return *p.LongContext
	}
	return p
}

func (p Price) cacheRead() float64 {
	if p.CacheReadPerMTok == 0 {
		return p.InputPerMTok
	}
	return p.CacheReadPerMTok
}

func (p Price) cacheWrite() float64 {
	if p.CacheWritePerMTok == 0 {
		return p.InputPerMTok
	}
	return p.CacheWritePerMTok
}

func (p Price) maxInputRate() float64 {
	return max(p.InputPerMTok, p.cacheRead(), p.cacheWrite())
}

func (p Price) Cost(u Usage) float64 {
	p = p.forPrompt(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens)
	const m = 1_000_000.0
	return float64(u.InputTokens)*p.InputPerMTok/m +
		float64(u.OutputTokens)*p.OutputPerMTok/m +
		float64(u.CacheReadTokens)*p.cacheRead()/m +
		float64(u.CacheWriteTokens)*p.cacheWrite()/m
}

type PriceTable map[string]Price

func (t PriceTable) Lookup(model string) (Price, error) {
	p, ok := t[model]
	if !ok {
		return Price{}, fmt.Errorf("llm: no price configured for model %q", model)
	}
	return p, nil
}

const PlaceholderModel = "placeholder-model"

func PlaceholderPrices() PriceTable {
	return PriceTable{
		PlaceholderModel: {
			InputPerMTok:      10,
			OutputPerMTok:     50,
			CacheReadPerMTok:  10,
			CacheWritePerMTok: 20,
		},
	}
}

const (
	AnthropicPricesVerified = "2026-12-29"
	AnthropicPricesSource   = "https://platform.claude.com/docs/en/about-claude/pricing"
)

func AnthropicPrices() PriceTable {
	return PriceTable{
		"claude-opus-5-6":   {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20, CacheWritePerMTok: 5},
		"claude-sonnet-5-6": {InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50},
		"claude-haiku-5-5": {
			InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheReadPerMTok: 0.01, CacheWritePerMTok: 0.125,
			LongContextAbove: 100_000,
			LongContext:      &Price{InputPerMTok: 0.50, OutputPerMTok: 2.50, CacheReadPerMTok: 0.05, CacheWritePerMTok: 0.625},
		},
	}
}
