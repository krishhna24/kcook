package bench

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type RunInfo struct {
	Provider        string         `json:"provider"`
	RequestedModel  string         `json:"requested_model"`
	Tier            string         `json:"tier"`
	Agents          []string       `json:"agents"`
	Tasks           []string       `json:"tasks"`
	Attempts        int            `json:"attempts"`
	Schedule        string         `json:"schedule"`
	Shuffle         bool           `json:"shuffle"`
	Seed            uint64         `json:"seed"`
	Order           [][]string     `json:"order,omitempty"`
	Status          string         `json:"status"`
	Detail          string         `json:"detail,omitempty"`
	Sessions        int            `json:"sessions"`
	Missing         []Cell         `json:"missing,omitempty"`
	ListPrices      llm.PriceTable `json:"-"`
	ListPriceSource string         `json:"list_price_source,omitempty"`
	RPM             float64        `json:"rpm,omitempty"`
	MaxCallsPerDay  int            `json:"max_calls_per_day,omitempty"`
	CallTimeout     time.Duration  `json:"call_timeout_ns,omitempty"`
	AgentTimeout    time.Duration  `json:"agent_timeout_ns,omitempty"`
}

type ConditionInfo struct {
	Key            string         `json:"key"`
	Provider       string         `json:"provider"`
	RequestedModel string         `json:"requested_model"`
	ServedModel    string         `json:"served_model"`
	Tier           string         `json:"tier"`
	FirstDay       string         `json:"first_day,omitempty"`
	LastDay        string         `json:"last_day,omitempty"`
	FirstExec      time.Time      `json:"first_exec"`
	LastExec       time.Time      `json:"last_exec"`
	Upstreams      map[string]int `json:"upstreams,omitempty"`
	Calls          int            `json:"calls"`
	Replayed       int            `json:"replayed,omitempty"`
}

type AgentHonesty struct {
	Agent               string        `json:"agent"`
	Planned             int           `json:"planned"`
	Started             int           `json:"started"`
	Completed           int           `json:"completed"`
	Graded              int           `json:"graded"`
	Missing             int           `json:"missing"`
	Executions          int           `json:"executions"`
	InfraExecutions     int           `json:"infra_executions"`
	InfraFailureRate    float64       `json:"infra_failure_rate"`
	Classes             map[Class]int `json:"classes"`
	Passed              int           `json:"passed"`
	PassRate            float64       `json:"pass_rate"`
	PassRateCI          Interval      `json:"pass_rate_ci"`
	SensitivityPassRate float64       `json:"sensitivity_pass_rate"`
	SensitivityCI       Interval      `json:"sensitivity_ci"`
	Calls               int           `json:"calls"`
	Requests            int           `json:"requests"`
	Retries             int           `json:"retries"`
	Tokens              int64         `json:"tokens"`
	CallsPerSolved      *float64      `json:"calls_per_solved"`
	TokensPerSolved     *float64      `json:"tokens_per_solved"`
	BilledUSD           float64       `json:"billed_usd"`
	ListPriceUSD        *float64      `json:"list_price_usd,omitempty"`
	MeanSamples         *float64      `json:"mean_samples,omitempty"`
	MeanSampleBudget    *float64      `json:"mean_sample_budget,omitempty"`
}

type ConditionReport struct {
	Condition     ConditionInfo  `json:"condition"`
	Agents        []AgentHonesty `json:"agents"`
	MissingSpread float64        `json:"missing_spread"`
	Balanced      bool           `json:"balanced"`
	Stats         *StatsReport   `json:"stats,omitempty"`
}

type HonestyReport struct {
	Run        RunInfo           `json:"run"`
	Conditions []ConditionReport `json:"conditions"`
	Notes      []string          `json:"notes,omitempty"`
}

const MaxMissingSpread = 0.05

func conditionKey(provider, requested, served string) string {
	return provider + "|" + requested + "|" + served
}

func ComputeHonesty(execs []Record, info RunInfo, o StatsOptions) (*HonestyReport, error) {
	rep := &HonestyReport{Run: info}
	type cond struct {
		info  ConditionInfo
		execs []Record
	}
	var conds []*cond
	byKey := map[string]*cond{}
	var unattributed []Record
	for _, r := range execs {
		served := r.LLM.Served()
		if served == "" {
			unattributed = append(unattributed, r)
			continue
		}
		k := conditionKey(info.Provider, info.RequestedModel, served)
		c, ok := byKey[k]
		if !ok {
			c = &cond{info: ConditionInfo{Key: k, Provider: info.Provider, RequestedModel: info.RequestedModel, ServedModel: served, Tier: info.Tier}}
			byKey[k] = c
			conds = append(conds, c)
		}
		c.execs = append(c.execs, r)
	}
	if len(conds) == 0 {
		k := conditionKey(info.Provider, info.RequestedModel, "")
		conds = []*cond{{info: ConditionInfo{Key: k, Provider: info.Provider, RequestedModel: info.RequestedModel, Tier: info.Tier}}}
	}
	if len(conds) > 1 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%d served models were seen, so the run splits into %d conditions; they are reported separately and never pooled. Records with no served model (no successful LLM call: noop, or attempts whose calls all failed) are listed under every condition.", len(conds), len(conds)))
	}
	for _, c := range conds {
		c.execs = append(c.execs, unattributed...)
	}
	for _, c := range conds {
		fillConditionInfo(&c.info, c.execs)
	}
	sort.SliceStable(conds, func(i, j int) bool { return conds[i].info.FirstExec.Before(conds[j].info.FirstExec) })

	planned := map[Cell]bool{}
	for _, a := range info.Agents {
		for _, t := range info.Tasks {
			for j := range info.Attempts {
				planned[Cell{Agent: a, TaskID: t, Attempt: j}] = true
			}
		}
	}
	for _, c := range conds {
		cr, err := conditionReport(c.info, c.execs, info, planned, len(conds) == 1, o)
		if err != nil {
			return nil, err
		}
		rep.Conditions = append(rep.Conditions, cr)
		if !cr.Balanced {
			rep.Notes = append(rep.Notes, fmt.Sprintf("condition %s: missing attempts are unbalanced across agents (spread %.1f points > %.0f); the missing-excluded pass rates may be biased, read the sensitivity line.", c.info.Key, 100*cr.MissingSpread, 100*MaxMissingSpread))
		}
	}
	if info.Tier == "free" {
		rep.Notes = append(rep.Notes, "$0 billed: every call ran on a free tier; list-price figures are what the same tokens would have cost, not money spent.")
	}
	return rep, nil
}

func fillConditionInfo(ci *ConditionInfo, execs []Record) {
	var days []string
	for _, r := range execs {
		if r.Exec != nil {
			if ci.FirstExec.IsZero() || r.Exec.Started.Before(ci.FirstExec) {
				ci.FirstExec = r.Exec.Started
			}
			if r.Exec.Finished.After(ci.LastExec) {
				ci.LastExec = r.Exec.Finished
			}
		}
		if r.LLM == nil || (ci.ServedModel != "" && r.LLM.Served() != ci.ServedModel) {
			continue
		}
		ci.Calls += r.LLM.Calls
		ci.Replayed += r.LLM.Replayed
		for d := range r.LLM.Epochs {
			days = append(days, d)
		}
		for u, n := range r.LLM.Upstreams {
			if ci.Upstreams == nil {
				ci.Upstreams = map[string]int{}
			}
			ci.Upstreams[u] += n
		}
	}
	sort.Strings(days)
	if len(days) > 0 {
		ci.FirstDay, ci.LastDay = days[0], days[len(days)-1]
	}
}

func conditionReport(ci ConditionInfo, execs []Record, info RunInfo, planned map[Cell]bool, single bool, o StatsOptions) (ConditionReport, error) {
	cr := ConditionReport{Condition: ci}
	final := map[Cell]Record{}
	started := map[Cell]bool{}
	for _, r := range execs {
		c := Cell{Agent: r.Agent, TaskID: r.TaskID, Attempt: r.AttemptIndex}
		started[c] = true
		if r.Class.Final() {
			final[c] = r
		}
	}
	cells := map[Cell]bool{}
	if single {
		for c := range planned {
			cells[c] = true
		}
	}
	for c := range started {
		cells[c] = true
	}

	var graded, sens []Record
	for _, a := range info.Agents {
		h := AgentHonesty{Agent: a, Classes: map[Class]int{}}
		var samples, budgets []float64
		for _, r := range execs {
			if r.Agent != a {
				continue
			}
			h.Executions++
			h.Classes[r.Class]++
			if r.Class == ClassInfra {
				h.InfraExecutions++
			}
			if r.LLM != nil {
				h.Calls += r.LLM.Calls
				h.Requests += r.LLM.Requests
				h.Retries += r.LLM.Retries
			}
			h.Tokens += r.Attempt.Tokens.Total()
			h.BilledUSD += r.Attempt.CostUSD
			if p, err := info.ListPrices.Lookup(info.RequestedModel); err == nil && info.ListPrices != nil {
				v := p.Cost(llm.Usage{
					InputTokens: int(r.Attempt.Tokens.Input), OutputTokens: int(r.Attempt.Tokens.Output),
					CacheReadTokens: int(r.Attempt.Tokens.CacheRead), CacheWriteTokens: int(r.Attempt.Tokens.CacheWrite),
				})
				if h.ListPriceUSD == nil {
					h.ListPriceUSD = new(float64)
				}
				*h.ListPriceUSD += v
			}
		}
		for _, t := range info.Tasks {
			for j := range info.Attempts {
				c := Cell{Agent: a, TaskID: t, Attempt: j}
				if !cells[c] {
					continue
				}
				h.Planned++
				if started[c] {
					h.Started++
				}
				r, ok := final[c]
				if ok {
					h.Completed++
					if r.Attempt.SampleBudget > 0 {
						samples = append(samples, float64(r.Attempt.Samples))
						budgets = append(budgets, float64(r.Attempt.SampleBudget))
					}
				}
				if ok && r.Class.Graded() {
					h.Graded++
					if r.Verdict.Passed {
						h.Passed++
					}
					graded = append(graded, r)
					sens = append(sens, r)
					continue
				}
				miss := Record{Agent: a, TaskID: t, AttemptIndex: j, Class: ClassInfra}
				if ok {
					miss = r
					miss.Verdict.Passed, miss.Verdict.Compiled = false, false
				} else if k, ok := kindOf(execs, t); ok {
					miss.Kind, miss.Difficulty = k.Kind, k.Difficulty
				}
				sens = append(sens, miss)
			}
		}
		h.Missing = h.Planned - h.Graded
		if h.Executions > 0 {
			h.InfraFailureRate = float64(h.InfraExecutions) / float64(h.Executions)
		}
		if h.Passed > 0 {
			c, t := float64(h.Calls)/float64(h.Passed), float64(h.Tokens)/float64(h.Passed)
			h.CallsPerSolved, h.TokensPerSolved = &c, &t
		}
		if len(samples) > 0 {
			ms, mb := mean(samples), mean(budgets)
			h.MeanSamples, h.MeanSampleBudget = &ms, &mb
		}
		cr.Agents = append(cr.Agents, h)
	}

	so := o
	if so.Baseline != "" && !hasAgent(graded, so.Baseline) {
		so.Baseline = ""
	}
	if len(graded) > 0 {
		st, err := ComputeStats(graded, so)
		if err != nil {
			return cr, err
		}
		st.Condition = ci.Key
		cr.Stats = st
		for i := range cr.Agents {
			if a, ok := findAggregate(st, cr.Agents[i].Agent); ok {
				cr.Agents[i].PassRate, cr.Agents[i].PassRateCI = a.PassRate, a.PassRateCI
			}
		}
	}
	if len(sens) > 0 {
		so.Baseline = ""
		st, err := ComputeStats(sens, so)
		if err != nil {
			return cr, err
		}
		for i := range cr.Agents {
			if a, ok := findAggregate(st, cr.Agents[i].Agent); ok {
				cr.Agents[i].SensitivityPassRate, cr.Agents[i].SensitivityCI = a.PassRate, a.PassRateCI
			}
		}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, h := range cr.Agents {
		if h.Planned == 0 {
			continue
		}
		f := float64(h.Missing) / float64(h.Planned)
		lo, hi = math.Min(lo, f), math.Max(hi, f)
	}
	if hi >= lo {
		cr.MissingSpread = hi - lo
	}
	cr.Balanced = cr.MissingSpread <= MaxMissingSpread+1e-12
	return cr, nil
}

func kindOf(execs []Record, task string) (Record, bool) {
	for _, r := range execs {
		if r.TaskID == task {
			return r, true
		}
	}
	return Record{}, false
}

func hasAgent(rs []Record, a string) bool {
	for _, r := range rs {
		if r.Agent == a {
			return true
		}
	}
	return false
}

func findAggregate(st *StatsReport, agent string) (AggregateStats, bool) {
	for _, a := range st.Aggregates {
		if a.Agent == agent && a.Group == "all" {
			return a, true
		}
	}
	return AggregateStats{}, false
}

func ptrOr(p *float64, format string) string {
	if p == nil {
		return "n/a"
	}
	return fmt.Sprintf(format, *p)
}

func (h *HonestyReport) Markdown() string {
	var b strings.Builder
	r := h.Run
	b.WriteString("## Run and conditions\n\n")
	fmt.Fprintf(&b, "Status: **%s**", r.Status)
	if r.Detail != "" {
		fmt.Fprintf(&b, " (%s)", r.Detail)
	}
	order := "tasks in suite order every round"
	if r.Shuffle {
		order = fmt.Sprintf("task order shuffled per round with seed %d", r.Seed)
	}
	fmt.Fprintf(&b, ". Schedule: %s over %d attempt(s), %s; %d session(s).\n", r.Schedule, r.Attempts, order, r.Sessions)
	fmt.Fprintf(&b, "Provider %s, requested model `%s`, tier %s.", r.Provider, r.RequestedModel, r.Tier)
	if r.RPM > 0 || r.MaxCallsPerDay > 0 || r.CallTimeout > 0 {
		fmt.Fprintf(&b, " Pacing %.4g RPM, cap %d requests/day (UTC), per-call timeout %s, agent wall time %s (pacing and backoff waits excluded).", r.RPM, r.MaxCallsPerDay, r.CallTimeout, r.AgentTimeout)
	}
	b.WriteString("\n")
	if len(r.Missing) > 0 {
		fmt.Fprintf(&b, "%d cell(s) have no final attempt.\n", len(r.Missing))
	}
	for _, c := range h.Conditions {
		ci := c.Condition
		served := ci.ServedModel
		if served == "" {
			served = "none reported"
		}
		fmt.Fprintf(&b, "\n### Condition: %s / requested `%s` / served `%s`\n\n", ci.Provider, ci.RequestedModel, served)
		window := "no live calls"
		if ci.FirstDay != "" {
			window = ci.FirstDay + " to " + ci.LastDay + " (UTC call dates)"
		}
		fmt.Fprintf(&b, "Date window: %s; executions %s to %s. Calls: %d", window,
			ci.FirstExec.UTC().Format(time.RFC3339), ci.LastExec.UTC().Format(time.RFC3339), ci.Calls)
		if ci.Replayed > 0 {
			fmt.Fprintf(&b, " (%d replayed from cassettes)", ci.Replayed)
		}
		if len(ci.Upstreams) > 0 {
			var us []string
			for u, n := range ci.Upstreams {
				us = append(us, fmt.Sprintf("%s %d", u, n))
			}
			sort.Strings(us)
			fmt.Fprintf(&b, "; upstreams: %s", strings.Join(us, ", "))
		}
		b.WriteString(".\n\n")
		b.WriteString("| Agent | Planned | Started | Completed | Graded | Infra-failure rate | Pass rate (graded) | CI | Sensitivity (missing = fail) | CI | Calls/solved | Tokens/solved | Requests (retries) | Billed ($) | List price ($) | Samples/budget |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---|---:|---|---:|---:|---:|---:|---:|---|\n")
		for _, a := range c.Agents {
			pr, ci1 := "n/a", "–"
			if a.Graded > 0 {
				pr, ci1 = fmt.Sprintf("%s (%d/%d)", pct(a.PassRate), a.Passed, a.Graded), a.PassRateCI.String()
			}
			sr, ci2 := "n/a", "–"
			if a.Planned > 0 {
				sr, ci2 = fmt.Sprintf("%s (%d/%d)", pct(a.SensitivityPassRate), a.Passed, a.Planned), a.SensitivityCI.String()
			}
			samp := "–"
			if a.MeanSamples != nil {
				samp = fmt.Sprintf("%.2f / %.2f", *a.MeanSamples, *a.MeanSampleBudget)
			}
			fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %s (%d/%d) | %s | %s | %s | %s | %s | %s | %d (%d) | %.4f | %s | %s |\n",
				a.Agent, a.Planned, a.Started, a.Completed, a.Graded, pct(a.InfraFailureRate), a.InfraExecutions, a.Executions,
				pr, ci1, sr, ci2, ptrOr(a.CallsPerSolved, "%.2f"), ptrOr(a.TokensPerSolved, "%.0f"),
				a.Requests, a.Retries, a.BilledUSD, ptrOr(a.ListPriceUSD, "%.4f"), samp)
		}
		if !c.Balanced {
			fmt.Fprintf(&b, "\nMissing attempts are unbalanced across agents (spread %.1f points): prefer the sensitivity column.\n", 100*c.MissingSpread)
		}
	}
	if len(h.Notes) > 0 {
		b.WriteString("\n")
		for _, n := range h.Notes {
			b.WriteString("- " + n + "\n")
		}
	}
	b.WriteString("\nClasses: pass, model_failure (validation failed, bad or no patch), model_timeout (the agent's own wall-time, tool or token budget), infra_failure (provider or network failure after identical-request retries, or quota; not counted, re-queued), invalid (harness error; not graded). Pass rates are over graded attempts; the sensitivity column counts every planned but ungraded attempt as a failure.\n")
	if r.ListPriceSource != "" {
		fmt.Fprintf(&b, "List prices: %s.\n", r.ListPriceSource)
	}
	return b.String()
}
