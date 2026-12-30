package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/spf13/pflag"

	"github.com/krishhna24/kcook/internal/agent"
	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/llm/anthropic"
	"github.com/krishhna24/kcook/internal/llm/openai"
	"github.com/krishhna24/kcook/internal/memory"
	"github.com/krishhna24/kcook/internal/plan"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

type llmFlags struct {
	Provider       string
	Model          string
	BaseURL        string
	BudgetUSD      float64
	budgetSet      bool
	MaxCalls       int
	maxCallsSet    bool
	MaxTotalTokens int
	Replay         string
	Record         string
	Script         string
	PriceTableDate string
	Fallback       []string
	anthropicModel string
}

const defaultBudgetUSD = 1

const defaultMaxCalls = 200

func providerNames() string {
	return "fake, " + anthropic.ProviderName + ", " + strings.Join(openai.Presets(), ", ")
}

func isFreeProvider(name string) bool { return openai.IsPreset(name) }

func knownProvider(name string) bool {
	return name == "fake" || name == anthropic.ProviderName || isFreeProvider(name)
}

func (l *llmFlags) register(f *pflag.FlagSet, anthropicModel string) {
	l.anthropicModel = anthropicModel
	f.StringVar(&l.Provider, "provider", "fake", "LLM provider: fake (never sends anything) | anthropic (live and paid unless --replay) | "+
		"gemini | openrouter | cloudflare | local ($0: free tiers or a local llama-server; need --model)")
	f.StringVar(&l.Model, "model", "", fmt.Sprintf("model ID (default: %s for fake, %s with --script, %s for anthropic; required for gemini, openrouter, cloudflare and local)", llm.PlaceholderModel, llm.ScriptedModel, anthropicModel))
	f.StringVar(&l.BaseURL, "base-url", "", "override the provider's API base URL (a proxy, or llama-server on another port); part of the cassette key, so pass the same value to --replay")
	f.Float64Var(&l.BudgetUSD, "budget-usd", defaultBudgetUSD, "hard cap on LLM spend in US dollars, checked before every call (must be given explicitly with --provider anthropic; not needed for the $0 providers)")
	f.IntVar(&l.MaxCalls, "max-calls", defaultMaxCalls, "hard cap on LLM calls for the whole command (always applied to the $0 providers, where it is the limit that binds; applied to others only when given)")
	f.IntVar(&l.MaxTotalTokens, "max-total-tokens", 0, "hard cap on LLM tokens (input + output) for the whole command, worst case reserved per call (0 = none)")
	f.StringVar(&l.Replay, "replay", "", "answer every LLM call from the cassettes in DIR; no network, no key, a miss is an error")
	f.StringVar(&l.Record, "record", "", "record every LLM call to cassettes in DIR (with --provider anthropic: LIVE, PAID calls)")
	f.StringVar(&l.Script, "script", "", "with --provider fake: play the replies of this script file in order (see testdata/demo)")
	f.StringVar(&l.PriceTableDate, "price-table-date", "", "date the price table was verified, for reports (default: the provider's)")
	f.StringArrayVar(&l.Fallback, "fallback-model", nil, "model to send the same request to when --model is overloaded (HTTP 503/529) after the provider's retries; "+
		"repeat for a chain tried in order (never used for 429 quota, auth or other 4xx errors); reports show the model that served")
}

func (l *llmFlags) bind(f *pflag.FlagSet) {
	l.budgetSet = f.Changed("budget-usd")
	l.maxCallsSet = f.Changed("max-calls")
}

type llmStack struct {
	Client     *llm.Budget
	Prices     llm.PriceTable
	Model      string
	PriceDate  string
	Mode       llm.Mode
	Script     *llm.Script
	Free       bool
	ListPrices llm.PriceTable
}

var fakeClient = func() llm.Client {
	return llm.ClientFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		return llm.Response{Model: req.Model, Content: "fake provider: no reply (use --script FILE or --replay DIR)", StopReason: llm.StopEndTurn}, ctx.Err()
	})
}

func (l llmFlags) build(warn io.Writer) (*llmStack, error) {
	if l.Replay != "" && l.Record != "" {
		return nil, errors.New("--replay and --record are exclusive: replay reads cassettes, record writes them")
	}
	if l.Script != "" && l.Provider != "fake" {
		return nil, fmt.Errorf("--script works with --provider fake only (got --provider %s)", l.Provider)
	}
	st := &llmStack{Mode: llm.ModePassthrough, Model: l.Model, PriceDate: l.PriceTableDate}
	dir := ""
	switch {
	case l.Replay != "":
		st.Mode, dir = llm.ModeReplay, l.Replay
		if fi, err := os.Stat(l.Replay); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("--replay %s: not a cassette directory (record one with --record DIR first)", l.Replay)
		}
	case l.Record != "":
		st.Mode, dir = llm.ModeRecord, l.Record
	}
	if l.MaxCalls < 0 || l.MaxTotalTokens < 0 {
		return nil, fmt.Errorf("--max-calls %d / --max-total-tokens %d: must not be negative", l.MaxCalls, l.MaxTotalTokens)
	}
	if l.BaseURL != "" && l.Provider == "fake" {
		return nil, errors.New("--base-url needs a network provider (anthropic, gemini, openrouter, cloudflare or local)")
	}
	if len(l.Fallback) > 0 && l.Provider == "fake" {
		return nil, errors.New("--fallback-model needs a network provider (anthropic, gemini, openrouter, cloudflare or local)")
	}
	var notes strings.Builder
	var provider llm.Client
	name := ""
	maxCalls := 0
	if l.maxCallsSet {
		maxCalls = l.MaxCalls
	}
	switch l.Provider {
	case "fake":
		switch {
		case l.Script != "":
			s, err := llm.LoadScript(l.Script)
			if err != nil {
				return nil, err
			}
			st.Script, provider = s, s.Fake()
			if st.Model == "" {
				st.Model = llm.ScriptedModel
			}
			st.Prices = llm.PriceTable{st.Model: {}}
			if st.PriceDate == "" {
				st.PriceDate = "scripted replies (no prices)"
			}
			notes.WriteString(s.Banner())
		default:
			provider = fakeClient()
			if st.Mode != llm.ModeReplay {
				notes.WriteString("note: --provider fake without --script or --replay answers every LLM call with an empty reply, so nothing is planned or synthesized\n")
			}
			if st.Model == "" {
				st.Model = llm.PlaceholderModel
			}
			st.Prices = llm.PriceTable{st.Model: llm.PlaceholderPrices()[llm.PlaceholderModel]}
			if st.PriceDate == "" {
				st.PriceDate = "placeholder prices"
			}
		}
	case anthropic.ProviderName:
		if !l.budgetSet {
			return nil, errors.New("--provider anthropic needs an explicit --budget-usd (the most this command may spend), even with --replay")
		}
		st.Model = cmp.Or(st.Model, l.anthropicModel, anthropic.ModelSonnet)
		st.Prices = llm.AnthropicPrices()
		if _, ok := st.Prices[st.Model]; !ok {
			return nil, fmt.Errorf("--model %q has no price in llm.AnthropicPrices, so the budget could not meter it", st.Model)
		}
		for _, m := range l.Fallback {
			if _, ok := st.Prices[m]; !ok {
				return nil, fmt.Errorf("--fallback-model %q has no price in llm.AnthropicPrices, so the budget could not meter it", m)
			}
		}
		if st.PriceDate == "" {
			st.PriceDate = llm.AnthropicPricesVerified
		}
		name = anthropic.ProviderName
		if st.Mode != llm.ModeReplay {
			fmt.Fprintf(&notes, "warning: --provider anthropic without --replay makes LIVE, PAID calls (cap $%.2f; prices verified %s, re-check %s)\n",
				l.BudgetUSD, llm.AnthropicPricesVerified, llm.AnthropicPricesSource)
		}
	default:
		if !knownProvider(l.Provider) {
			return nil, fmt.Errorf("--provider %q: want one of %s", l.Provider, providerNames())
		}
		if st.Model == "" {
			return nil, fmt.Errorf("--provider %s needs --model (no default: name the exact model ID, e.g. %s)", l.Provider, exampleModel(l.Provider))
		}
		if l.MaxCalls <= 0 {
			return nil, fmt.Errorf("--provider %s needs --max-calls > 0 (the call cap is the only limit a $0 run has)", l.Provider)
		}
		maxCalls = l.MaxCalls
		st.Free = true
		models := append([]string{st.Model}, l.Fallback...)
		st.Prices = openai.ZeroPrices(models...)
		for _, m := range models {
			if p, ok := openai.ListPriceEstimates()[m]; ok {
				if st.ListPrices == nil {
					st.ListPrices = llm.PriceTable{}
				}
				st.ListPrices[m] = p
			}
		}
		if st.PriceDate == "" {
			st.PriceDate = "$0 (free tier or local; list-price estimate verified " + openai.ListPricesVerified + ")"
		}
		name = l.Provider
		if st.Mode != llm.ModeReplay {
			fmt.Fprintf(&notes, "note: --provider %s without --replay makes LIVE calls to %s ($0 billed; at most %d calls", l.Provider, providerHost(l.Provider, l.BaseURL), maxCalls)
			if l.MaxTotalTokens > 0 {
				fmt.Fprintf(&notes, ", %d tokens", l.MaxTotalTokens)
			}
			notes.WriteString(")\n")
			switch l.Provider {
			case "gemini":
				notes.WriteString("note: Gemini free-tier prompts may be used to improve Google products and read by human reviewers (Gemini API terms); send no secrets\n")
			case "openrouter":
				notes.WriteString("note: OpenRouter :free models allow 50 requests/day without purchased credits; failed calls may count\n")
			}
		}
		if !l.budgetSet {
			l.BudgetUSD = defaultBudgetUSD
		}
	}
	if err := checkFallbacks(st.Model, l.Fallback); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(warn, notes.String()); err != nil {
		return nil, err
	}
	if l.BudgetUSD <= 0 {
		return nil, fmt.Errorf("--budget-usd %v: must be positive", l.BudgetUSD)
	}
	c, err := llm.New(llm.Options{
		Provider: provider, ProviderName: name, ProviderConfig: llm.ProviderConfig{BaseURL: l.BaseURL},
		Mode: st.Mode, CassetteDir: dir, CapUSD: l.BudgetUSD, Prices: st.Prices, MaxCalls: maxCalls, MaxTokens: l.MaxTotalTokens,
		FallbackModels: l.Fallback,
	})
	if err != nil {
		return nil, err
	}
	st.Client = c
	return st, nil
}

func checkFallbacks(model string, fallbacks []string) error {
	seen := map[string]bool{model: true}
	for _, m := range fallbacks {
		if m == "" || seen[m] {
			return fmt.Errorf("--fallback-model %q: must be a model other than --model and the earlier fallbacks", m)
		}
		seen[m] = true
	}
	return nil
}

func exampleModel(provider string) string {
	switch provider {
	case "gemini":
		return "gemini-3.8-flash"
	case "openrouter":
		return "z-ai/glm-5.3:free"
	case "cloudflare":
		return "@cf/openai/gpt-oss-120b"
	}
	return "the GGUF name llama-server reports"
}

func providerHost(provider, baseURL string) string {
	if baseURL != "" {
		return llm.HostOf(baseURL)
	}
	if info, ok := llm.LookupProviderInfo(provider); ok {
		return llm.HostOf(info.DefaultBaseURL)
	}
	return provider
}

func cassetteHint(err error) error {
	if errors.Is(err, llm.ErrCassetteMiss) {
		return fmt.Errorf("%w\n(no recording for this prompt: the prompt changed since it was recorded, or it never was, or it was recorded with another --provider, --base-url or attempt index; --record DIR records it, which is a live call (paid with --provider anthropic))", err)
	}
	if errors.Is(err, llm.ErrLimitExceeded) {
		return fmt.Errorf("%w\n(the --max-calls / --max-total-tokens cap is used up: the run stopped cleanly; raise the cap or resume after the provider's quota resets)", err)
	}
	if errors.Is(err, llm.ErrFakeExhausted) {
		return fmt.Errorf("%w\n(the --script file has no reply left for this call: add one, or lower --max-repairs)", err)
	}
	return err
}

type charFlags struct {
	Ranker  string
	Hops    int
	Tokens  int
	FanIn   int
	Related int
	Diverse bool
}

const (
	defaultRanker        = "view"
	defaultContextTokens = 8000
	defaultMaxFanIn      = 50
)

func (c *charFlags) register(f *pflag.FlagSet) {
	f.StringVar(&c.Ranker, "ranker", defaultRanker, `context ranker: view (predicted-callee view, score-weighted and cost-aware) | default (RefCount/Dist, the M2 spec baseline) | distance (fixed k-hop)`)
	f.IntVar(&c.Hops, "hops", characterize.DefaultHops, "dependency hops from each related callback")
	f.IntVar(&c.Tokens, "context-tokens", defaultContextTokens, "token budget of the characterization context (0 = unlimited)")
	f.IntVar(&c.FanIn, "max-fan-in", defaultMaxFanIn, "keep but do not expand symbols used by more than this many symbols (0 = no limit)")
	f.IntVar(&c.Related, "related", characterize.DefaultMaxRelated, "maximum related functions")
	f.BoolVar(&c.Diverse, "diverse", false, "pick related functions for arity/aggregate/window shape coverage")
}

func defaultCharFlags() charFlags {
	return charFlags{
		Ranker: defaultRanker, Hops: characterize.DefaultHops, Tokens: defaultContextTokens,
		FanIn: defaultMaxFanIn, Related: characterize.DefaultMaxRelated,
	}
}

func (c charFlags) options() (characterize.Options, error) {
	o := characterize.Options{
		Related: characterize.RelatedOptions{MaxRelated: c.Related, Diverse: c.Diverse},
		Context: characterize.ContextOptions{Hops: c.Hops, MaxFanIn: c.FanIn, Budget: characterize.Budget{MaxTokens: c.Tokens}},
	}
	switch c.Ranker {
	case "view":
		o.Context.Predict = true
		o.Context.Ranker = characterize.ViewRanker{CostAware: true}
	case "default":
	case "distance":
		o.Context.Ranker = characterize.DistanceRanker{}
	default:
		return o, fmt.Errorf("--ranker %q: want view, default or distance", c.Ranker)
	}
	return o, nil
}

func scoreOptions(root string, mask []string) (plan.ScoreOptions, error) {
	api, err := sqlite.APINames(root)
	if err != nil {
		return plan.ScoreOptions{}, err
	}
	ext := make(map[string]bool, len(plan.DefaultExterns)+len(api))
	for n := range plan.DefaultExterns {
		ext[n] = true
	}
	for n := range api {
		ext[n] = true
	}
	return plan.ScoreOptions{Masked: mask, Externs: ext}, nil
}

func errNoIndex(dbPath string, err error) error {
	return fmt.Errorf("no index in %s (%w): run `kcook index workspace/sqlite` first (or pass --db)", dbPath, err)
}

func openIndex(ctx context.Context, dbPath string) (*store.Store, *store.Loaded, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, nil, errNoIndex(dbPath, err)
	}
	s, err := store.Open(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	l, err := s.LoadIndex(ctx, "")
	if err != nil {
		return nil, nil, errors.Join(errNoIndex(dbPath, err), s.Close())
	}
	return s, l, nil
}

type sessionWiring struct {
	LLM       *llmStack
	Provider  string
	Store     *store.Store
	Pipeline  *validate.Pipeline
	Level     validate.Level
	Planner   string
	Approved  *approvedPlan
	Char      charFlags
	Policy    synth.ModePolicy
	Limits    agent.Limits
	ReportDir string
	Keep      bool
	Log       io.Writer
	MaxTokens int
	Effort    string
}

func validatePlanner(name string) error {
	switch name {
	case "m3", "single":
		return nil
	}
	return fmt.Errorf("--planner %q: want m3 or single", name)
}

func (w sessionWiring) config(ctx context.Context, root string, req characterize.Request, target string) (agent.Config, *index.Index, error) {
	if err := validatePlanner(w.Planner); err != nil {
		return agent.Config{}, nil, err
	}
	copts, err := w.Char.options()
	if err != nil {
		return agent.Config{}, nil, err
	}
	ix, err := index.Build(ctx, root, index.Options{})
	if err != nil {
		return agent.Config{}, nil, fmt.Errorf("index the session tree: %w", err)
	}
	regs, err := sqlite.Adapter{}.Registrations(ix)
	if err != nil {
		return agent.Config{}, nil, err
	}
	note := func(string) {}
	if w.Log != nil {
		logger := log.New(w.Log, "", 0)
		note = func(s string) { logger.Println(s) }
	}
	source := characterize.NewDirSource(root)
	primary := &agent.CharacterizeAdapter{Index: ix, Registrations: regs, Source: source, Request: req, Options: copts}
	char := &agent.AutoCharacterizer{
		Primary:  primary,
		Fallback: &agent.FallbackCharacterizer{Index: ix, Registrations: regs, Source: source, Exclude: req.Mask},
		Note:     note,
	}
	var planner agent.Planner = agent.SingleUnitPlanner{}
	if w.Planner == "m3" {
		so, err := scoreOptions(root, req.Mask)
		if err != nil {
			return agent.Config{}, nil, err
		}
		planner = &agent.PlanAdapter{Index: ix, Registrations: regs, Request: req, Characterizer: primary, Score: so, Note: note}
	}
	if w.Approved != nil {
		planner = agent.ApprovedPlanner{Approved: w.Approved.Plan, R: w.Approved.R, Fallback: planner}
	}
	cfg := agent.Config{
		Store: w.Store, LLM: w.LLM.Client, Budget: w.LLM.Client, Prices: w.LLM.Prices, PriceTableDate: w.LLM.PriceDate,
		Model: w.LLM.Model, MaxTokens: w.MaxTokens, Effort: w.Effort, Policy: w.Policy,
		Characterizer: char, Planner: planner, Validator: agent.PipelineValidator{Pipeline: w.Pipeline},
		Decls:  &agent.IndexDeclarations{Index: ix, Source: source, PreferFile: target},
		Memory: memory.New(w.Store, memory.DefaultGate), Shape: agent.SQLiteShape,
		ReportDir: w.ReportDir, KeepWorktree: w.Keep, MaxLevel: w.Level, Log: w.Log, Limits: w.Limits,
	}
	if w.Provider == "fake" {
		cfg.Temperature = new(0.0)
	}
	return cfg, ix, nil
}

func pipelineFor(level string, env *validate.EnvReport) (*validate.Pipeline, validate.Level, error) {
	p := &validate.Pipeline{Engine: sqlite.Adapter{}, Env: env, Testfixture: validate.TestfixtureOptions{Disabled: true}}
	switch level {
	case "L1", "l1":
		p.MaxLevel = validate.L1
	case "L2", "l2":
		p.MaxLevel = validate.L2
	case "L3", "l3":
		p.MaxLevel = validate.L3
	case "full", "FULL":
		p.MaxLevel = validate.L3
		p.Testfixture.Disabled = false
		p.Boundary.Enabled = true
	default:
		return nil, 0, fmt.Errorf("validation level %q: want L1, L2, L3 or full", level)
	}
	return p, p.MaxLevel, nil
}
