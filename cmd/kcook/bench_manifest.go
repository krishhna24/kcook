package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const benchRunFile = "run.json"

type benchManifest struct {
	Version  int             `json:"version"`
	Created  time.Time       `json:"created"`
	Updated  time.Time       `json:"updated"`
	Sessions int             `json:"sessions"`
	Status   string          `json:"status"`
	Detail   string          `json:"detail,omitempty"`
	Model    string          `json:"model"`
	Options  manifestOptions `json:"options"`
}

type manifestOptions struct {
	Suite          string        `json:"suite"`
	Agents         string        `json:"agents"`
	Attempts       int           `json:"attempts"`
	Tasks          string        `json:"tasks,omitempty"`
	Sealed         bool          `json:"sealed,omitempty"`
	Provider       string        `json:"provider"`
	Model          string        `json:"model,omitempty"`
	Fallback       []string      `json:"fallback_models,omitempty"`
	MaxTokens      int           `json:"max_tokens,omitempty"`
	Effort         string        `json:"effort,omitempty"`
	BudgetUSD      float64       `json:"budget_usd"`
	BudgetSet      bool          `json:"budget_set,omitempty"`
	Replay         string        `json:"replay,omitempty"`
	Record         string        `json:"record,omitempty"`
	Script         string        `json:"script,omitempty"`
	PriceTableDate string        `json:"price_table_date,omitempty"`
	KcookLevel     string        `json:"kcook_level"`
	Planner        string        `json:"planner"`
	SuitesDir      string        `json:"suites"`
	Src            string        `json:"src"`
	History        string        `json:"history,omitempty"`
	Validate       string        `json:"validate"`
	Timeout        time.Duration `json:"timeout_ns"`
	CaseTO         time.Duration `json:"case_timeout_ns"`
	Jobs           int           `json:"jobs,omitempty"`
	Seed           uint64        `json:"seed"`
	Baseline       string        `json:"baseline,omitempty"`
	CallTimeout    time.Duration `json:"call_timeout_ns"`
	MaxCallsPerDay int           `json:"max_calls_per_day,omitempty"`
	RPM            float64       `json:"rpm,omitempty"`
	MaxRetries     int           `json:"max_retries"`
	Shuffle        bool          `json:"shuffle,omitempty"`
	BaseURL        string        `json:"base_url,omitempty"`
	MaxCalls       int           `json:"max_calls,omitempty"`
	MaxCallsSet    bool          `json:"max_calls_set,omitempty"`
	MaxTotalTokens int           `json:"max_total_tokens,omitempty"`
}

func manifestOf(o benchOptions) manifestOptions {
	return manifestOptions{
		Suite: o.Suite, Agents: o.Agents, Attempts: o.Attempts, Tasks: o.Tasks, Sealed: o.Sealed,
		Provider: o.LLM.Provider, Model: o.LLM.Model, Fallback: o.LLM.Fallback, MaxTokens: o.MaxTokens, Effort: o.Effort, BudgetUSD: o.LLM.BudgetUSD, BudgetSet: o.LLM.budgetSet,
		Replay: o.LLM.Replay, Record: o.LLM.Record, Script: o.LLM.Script, PriceTableDate: o.LLM.PriceTableDate,
		KcookLevel: o.KcookLevel, Planner: o.Planner, SuitesDir: o.SuitesDir, Src: o.Src, History: o.History,
		Validate: o.Validate, Timeout: o.Timeout, CaseTO: o.CaseTO, Jobs: o.Jobs, Seed: o.Seed, Baseline: o.Baseline,
		CallTimeout: o.CallTimeout, MaxCallsPerDay: o.MaxCallsPerDay, RPM: o.RPM, MaxRetries: o.MaxRetries, Shuffle: o.Shuffle,
		BaseURL: o.LLM.BaseURL, MaxCalls: o.LLM.MaxCalls, MaxCallsSet: o.LLM.maxCallsSet, MaxTotalTokens: o.LLM.MaxTotalTokens,
	}
}

func readManifest(dir string) (*benchManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, benchRunFile))
	if err != nil {
		return nil, fmt.Errorf("--resume %s: %w (is it a kcook bench --out directory?)", dir, err)
	}
	var m benchManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("--resume %s: %s: %w", dir, benchRunFile, err)
	}
	return &m, nil
}

func writeManifest(dir string, m *benchManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, benchRunFile+".tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, benchRunFile))
}

func resumeOptions(o benchOptions) (benchOptions, *benchManifest, error) {
	dir, err := filepath.Abs(o.Resume)
	if err != nil {
		return o, nil, err
	}
	m, err := readManifest(dir)
	if err != nil {
		return o, nil, err
	}
	if o.Out != "" {
		if abs, _ := filepath.Abs(o.Out); abs != dir {
			return o, nil, fmt.Errorf("--resume %s with --out %s: a resumed run writes to its own directory", o.Resume, o.Out)
		}
	}
	mo := m.Options
	ch := func(name string) bool { return o.changed[name] }
	type locked struct {
		flag     string
		now, was any
	}
	srcAbs := func(p string) string {
		if p == "" {
			return ""
		}
		a, _ := filepath.Abs(p)
		return a
	}
	for _, l := range []locked{
		{"suite", o.Suite, mo.Suite},
		{"agent", o.Agents, mo.Agents},
		{"tasks", o.Tasks, mo.Tasks},
		{"sealed", o.Sealed, mo.Sealed},
		{"provider", o.LLM.Provider, mo.Provider},
		{"model", o.LLM.Model, mo.Model},
		{"script", o.LLM.Script, mo.Script},
		{"base-url", o.LLM.BaseURL, mo.BaseURL},
		{"fallback-model", o.LLM.Fallback, mo.Fallback},
		{"max-tokens", o.MaxTokens, mo.MaxTokens},
		{"effort", o.Effort, mo.Effort},
		{"kcook-level", o.KcookLevel, mo.KcookLevel},
		{"planner", o.Planner, mo.Planner},
		{"validate", o.Validate, mo.Validate},
		{"timeout", o.Timeout, mo.Timeout},
		{"case-timeout", o.CaseTO, mo.CaseTO},
		{"seed", o.Seed, mo.Seed},
		{"shuffle", o.Shuffle, mo.Shuffle},
		{"suites", srcAbs(o.SuitesDir), mo.SuitesDir},
		{"src", srcAbs(o.Src), mo.Src},
		{"history", srcAbs(o.History), mo.History},
	} {
		if ch(l.flag) && fmt.Sprint(l.now) != fmt.Sprint(l.was) {
			return o, nil, fmt.Errorf("--resume: --%s %v differs from the run's %v; a different setting is a different condition, so start a new --out", l.flag, l.now, l.was)
		}
	}
	n := o
	n.Out, n.Resume = dir, o.Resume
	n.Suite, n.Agents, n.Tasks, n.Sealed = mo.Suite, mo.Agents, mo.Tasks, mo.Sealed
	n.LLM.Provider, n.LLM.Model, n.LLM.Script, n.LLM.BaseURL = mo.Provider, mo.Model, mo.Script, mo.BaseURL
	if !ch("max-calls") {
		n.LLM.MaxCalls, n.LLM.maxCallsSet = mo.MaxCalls, mo.MaxCallsSet
	}
	if !ch("max-total-tokens") {
		n.LLM.MaxTotalTokens = mo.MaxTotalTokens
	}
	n.KcookLevel, n.Planner, n.Validate, n.Timeout, n.CaseTO, n.Seed = mo.KcookLevel, mo.Planner, mo.Validate, mo.Timeout, mo.CaseTO, mo.Seed
	n.SuitesDir, n.Src, n.History, n.Shuffle = mo.SuitesDir, mo.Src, mo.History, mo.Shuffle
	if !ch("attempts") {
		n.Attempts = mo.Attempts
	} else if n.Attempts < mo.Attempts {
		return o, nil, fmt.Errorf("--resume: --attempts %d is below the run's %d (attempts can only be added)", n.Attempts, mo.Attempts)
	}
	if !ch("budget-usd") {
		n.LLM.BudgetUSD, n.LLM.budgetSet = mo.BudgetUSD, mo.BudgetSet
	}
	if !ch("replay") && !ch("record") {
		n.LLM.Replay, n.LLM.Record = mo.Replay, mo.Record
	}
	if !ch("price-table-date") {
		n.LLM.PriceTableDate = mo.PriceTableDate
	}
	if !ch("jobs") {
		n.Jobs = mo.Jobs
	}
	if !ch("baseline") {
		n.Baseline = mo.Baseline
	}
	if !ch("call-timeout") {
		n.CallTimeout = mo.CallTimeout
	}
	if !ch("max-calls-per-day") {
		n.MaxCallsPerDay = mo.MaxCallsPerDay
	}
	if !ch("rpm") {
		n.RPM = mo.RPM
	}
	if !ch("max-retries") {
		n.MaxRetries = mo.MaxRetries
	}
	return n, m, nil
}
