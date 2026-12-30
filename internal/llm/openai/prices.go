package openai

import "github.com/krishhna24/kcook/internal/llm"

func ZeroPrices(models ...string) llm.PriceTable {
	t := make(llm.PriceTable, len(models))
	for _, m := range models {
		t[m] = llm.Price{}
	}
	return t
}

const (
	ListPricesVerified = "2026-12-29"
	ListPricesNote     = "list-price estimate: what the same tokens would cost on the paid tier (nothing was billed); " +
		"prices read on " + ListPricesVerified + " from " + geminiPricesSource + " and " + cloudflarePricesSource
	geminiPricesSource     = "https://aistudio.google.com/docs/pricing"
	cloudflarePricesSource = "https://developers.cloudflare.com/workers-ai/platform/pricing/"
)

func ListPriceEstimates() llm.PriceTable {
	return llm.PriceTable{
		"gemini-3.8-flash":       {InputPerMTok: 1.50, OutputPerMTok: 7.50, CacheReadPerMTok: 0.15},
		"gemini-3.6-flash":       {InputPerMTok: 1.50, OutputPerMTok: 7.50, CacheReadPerMTok: 0.15},
		"gemini-3.5-flash-lite":  {InputPerMTok: 0.30, OutputPerMTok: 2.50, CacheReadPerMTok: 0.03},
		"gemini-3.1-flash-lite":  {InputPerMTok: 0.25, OutputPerMTok: 1.50, CacheReadPerMTok: 0.025},
		"gemini-3-flash-preview": {InputPerMTok: 0.50, OutputPerMTok: 3.00, CacheReadPerMTok: 0.05},
		"gemini-2.5-flash-lite":  {InputPerMTok: 0.10, OutputPerMTok: 0.40, CacheReadPerMTok: 0.01},

		"@cf/openai/gpt-oss-120b":             {InputPerMTok: 0.35, OutputPerMTok: 0.75},
		"@cf/openai/gpt-oss-20b":              {InputPerMTok: 0.20, OutputPerMTok: 0.30},
		"@cf/qwen/qwen2.5-coder-32b-instruct": {InputPerMTok: 0.66, OutputPerMTok: 1.00},
	}
}
