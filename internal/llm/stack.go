package llm

import "errors"

type Options struct {
	Provider       Client
	ProviderName   string
	ProviderConfig ProviderConfig
	Mode           Mode
	CassetteDir    string
	CapUSD         float64
	Prices         PriceTable
	MaxCalls       int
	MaxTokens      int
	Estimator      Estimator
	FallbackModels []string
}

func New(opts Options) (*Budget, error) {
	if opts.Mode == "" {
		return nil, errors.New("llm: Options.Mode is required (replay, record or passthrough)")
	}
	provider := opts.Provider
	if provider == nil && opts.ProviderName != "" && opts.Mode != ModeReplay {
		p, err := NewProvider(opts.ProviderName, opts.ProviderConfig)
		if err != nil {
			return nil, err
		}
		provider = p
	}
	if provider != nil {
		provider = Fallback(provider, opts.FallbackModels)
	}
	co := CassetteOptions{}
	if opts.ProviderName != "" {
		co.Provider = opts.ProviderName
		co.BaseURL = opts.ProviderConfig.BaseURL
		if info, ok := LookupProviderInfo(opts.ProviderName); ok {
			if co.BaseURL == "" {
				co.BaseURL = info.DefaultBaseURL
			}
			co.LegacyV1 = info.LegacyV1
		}
	}
	cas, err := NewCassette(opts.CassetteDir, opts.Mode, provider, co)
	if err != nil {
		return nil, err
	}
	return NewBudget(cas, BudgetOptions{
		CapUSD: opts.CapUSD, Prices: opts.Prices, MaxCalls: opts.MaxCalls,
		MaxTokens: opts.MaxTokens, Estimator: opts.Estimator, FallbackModels: opts.FallbackModels,
	})
}
