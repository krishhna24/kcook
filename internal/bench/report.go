package bench

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Track string

const (
	TrackMasked     Track = "masked"
	TrackPostCutoff Track = "post-cutoff"
	TrackMissing    Track = "missing"
)

var Tracks = []Track{TrackMasked, TrackPostCutoff, TrackMissing}

func TrackOf(k Kind) Track {
	switch k {
	case KindContamination:
		return TrackPostCutoff
	case KindMissing:
		return TrackMissing
	default:
		return TrackMasked
	}
}

type PerTaskStats struct {
	Agent       string     `json:"agent"`
	TaskID      string     `json:"task_id"`
	Kind        Kind       `json:"kind"`
	Track       Track      `json:"track"`
	Difficulty  Difficulty `json:"difficulty,omitempty"`
	Attempts    int        `json:"attempts"`
	Compiled    int        `json:"compiled"`
	Passed      int        `json:"passed"`
	PassRate    float64    `json:"pass_rate"`
	PassRateCI  Interval   `json:"pass_rate_ci"`
	CostUSD     float64    `json:"cost_usd"`
	Tokens      int64      `json:"tokens"`
	AgentErrors int        `json:"agent_errors"`
	InfraErrors int        `json:"infra_errors"`
}

type TaskOutcome string

func (o TaskOutcome) of(t PerTaskStats) bool {
	switch o {
	case OutcomeAny:
		return t.Passed > 0
	case OutcomeAll:
		return t.Passed == t.Attempts
	default:
		return 2*t.Passed > t.Attempts
	}
}

func PerTask(recs []Record, level float64) ([]PerTaskStats, error) {
	if level == 0 {
		level = 0.95
	}
	type key struct{ agent, task string }
	pos := map[key]int{}
	var out []PerTaskStats
	for _, r := range recs {
		k := key{r.Agent, r.TaskID}
		i, ok := pos[k]
		if !ok {
			i = len(out)
			pos[k] = i
			out = append(out, PerTaskStats{Agent: r.Agent, TaskID: r.TaskID, Kind: r.Kind, Track: TrackOf(r.Kind), Difficulty: r.Difficulty})
		}
		t := &out[i]
		if t.Kind != r.Kind {
			return nil, fmt.Errorf("bench: task %s has records of kind %s and %s", r.TaskID, t.Kind, r.Kind)
		}
		t.Attempts++
		if r.Verdict.Compiled {
			t.Compiled++
		}
		if r.Verdict.Passed {
			t.Passed++
		}
		t.CostUSD += r.Attempt.CostUSD
		t.Tokens += r.Attempt.Tokens.Total()
		if r.Attempt.Err != "" {
			t.AgentErrors++
		}
		if r.InfraErr != "" {
			t.InfraErrors++
		}
	}
	for i := range out {
		t := &out[i]
		t.PassRate = float64(t.Passed) / float64(t.Attempts)
		ci, err := JeffreysInterval(t.Passed, t.Attempts, level)
		if err != nil {
			return nil, err
		}
		t.PassRateCI = ci
	}
	return out, nil
}

type KMetric struct {
	K     int       `json:"k"`
	Value float64   `json:"value"`
	CI    *Interval `json:"ci,omitempty"`
}

type AggregateStats struct {
	Agent            string    `json:"agent"`
	Group            string    `json:"group"`
	Tasks            int       `json:"tasks"`
	Attempts         int       `json:"attempts"`
	Successes        int       `json:"successes"`
	MinAttempts      int       `json:"min_attempts_per_task"`
	MaxAttempts      int       `json:"max_attempts_per_task"`
	PassRate         float64   `json:"pass_rate"`
	PassRateCI       Interval  `json:"pass_rate_ci"`
	Wilson           *Interval `json:"wilson,omitempty"`
	Jeffreys         *Interval `json:"jeffreys,omitempty"`
	PassAtK          []KMetric `json:"pass_at_k,omitempty"`
	PassHatK         []KMetric `json:"pass_hat_k,omitempty"`
	CompileRate      float64   `json:"compile_rate"`
	CostUSD          float64   `json:"cost_usd"`
	Tokens           int64     `json:"tokens"`
	CostPerSuccess   *float64  `json:"cost_per_success_usd"`
	TokensPerSuccess *float64  `json:"tokens_per_success"`
	AgentErrors      int       `json:"agent_errors"`
	InfraErrors      int       `json:"infra_errors"`
}

type Comparison struct {
	Baseline      string            `json:"baseline"`
	Candidate     string            `json:"candidate"`
	Tasks         int               `json:"paired_tasks"`
	Unpaired      []string          `json:"unpaired,omitempty"`
	BaselineRate  float64           `json:"baseline_pass_rate"`
	CandidateRate float64           `json:"candidate_pass_rate"`
	Delta         float64           `json:"delta"`
	DeltaCI       Interval          `json:"delta_ci"`
	McNemar       McNemarResult     `json:"mcnemar"`
	Permutation   PermutationResult `json:"permutation"`
	PrimaryP      float64           `json:"primary_p"`
	HolmP         float64           `json:"holm_p"`
	Significant   bool              `json:"significant"`
}

type StatsOptions struct {
	Ks               []int              `json:"ks"`
	Level            float64            `json:"level"`
	BootstrapSamples int                `json:"bootstrap_samples"`
	Seed             uint64             `json:"seed"`
	Baseline         string             `json:"baseline,omitempty"`
	Primary          string             `json:"primary"`
	Outcome          TaskOutcome        `json:"outcome"`
	Alpha            float64            `json:"alpha"`
	Permutation      PermutationOptions `json:"permutation"`
	PriceTableDate   string             `json:"price_table_date,omitempty"`
}

func (o StatsOptions) withDefaults() (StatsOptions, error) {
	if len(o.Ks) == 0 {
		o.Ks = []int{1, 5}
	}
	for _, k := range o.Ks {
		if k < 1 {
			return o, fmt.Errorf("bench: k=%d must be >= 1", k)
		}
	}
	if o.Level == 0 {
		o.Level = 0.95
	}
	if o.BootstrapSamples == 0 {
		o.BootstrapSamples = 10000
	}
	if o.Primary == "" {
		o.Primary = "permutation"
	}
	if o.Primary != "permutation" && o.Primary != "mcnemar" {
		return o, fmt.Errorf("bench: unknown primary test %q", o.Primary)
	}
	if o.Outcome == "" {
		o.Outcome = OutcomeMajority
	}
	if o.Alpha == 0 {
		o.Alpha = 0.05
	}
	o.Permutation.Seed = o.Seed
	return o, nil
}

func (o StatsOptions) bootstrap() BootstrapOptions {
	return BootstrapOptions{Samples: o.BootstrapSamples, Seed: o.Seed, Level: o.Level}
}

type StatsReport struct {
	Condition   string           `json:"condition,omitempty"`
	Options     StatsOptions     `json:"options"`
	Aggregates  []AggregateStats `json:"aggregates"`
	Comparisons []Comparison     `json:"comparisons,omitempty"`
	Tasks       []PerTaskStats   `json:"tasks"`
	Honesty     *HonestyReport   `json:"honesty,omitempty"`
}

func ComputeStats(recs []Record, o StatsOptions) (*StatsReport, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	tasks, err := PerTask(recs, o.Level)
	if err != nil {
		return nil, err
	}
	rep := &StatsReport{Options: o, Tasks: tasks}

	var agents []string
	byAgent := map[string][]PerTaskStats{}
	for _, t := range tasks {
		if _, ok := byAgent[t.Agent]; !ok {
			agents = append(agents, t.Agent)
		}
		byAgent[t.Agent] = append(byAgent[t.Agent], t)
	}
	for _, ag := range agents {
		mine := byAgent[ag]
		a, err := aggregate(ag, "all", mine, o)
		if err != nil {
			return nil, err
		}
		rep.Aggregates = append(rep.Aggregates, a)
		for _, tr := range Tracks {
			var g []PerTaskStats
			for _, t := range mine {
				if t.Track == tr {
					g = append(g, t)
				}
			}
			if len(g) == 0 {
				continue
			}
			a, err := aggregate(ag, "track="+string(tr), g, o)
			if err != nil {
				return nil, err
			}
			rep.Aggregates = append(rep.Aggregates, a)
		}
	}

	if o.Baseline != "" {
		base, ok := byAgent[o.Baseline]
		if !ok {
			return nil, fmt.Errorf("bench: baseline %q has no records", o.Baseline)
		}
		for _, ag := range agents {
			if ag == o.Baseline {
				continue
			}
			c, err := compare(base, byAgent[ag], o)
			if err != nil {
				return nil, err
			}
			rep.Comparisons = append(rep.Comparisons, c)
		}
		ps := make([]float64, len(rep.Comparisons))
		for i, c := range rep.Comparisons {
			ps[i] = c.PrimaryP
		}
		for i, adj := range HolmBonferroni(ps) {
			rep.Comparisons[i].HolmP = adj
			rep.Comparisons[i].Significant = adj <= o.Alpha
		}
	}
	return rep, nil
}

func aggregate(agent, group string, ts []PerTaskStats, o StatsOptions) (AggregateStats, error) {
	a := AggregateStats{Agent: agent, Group: group, Tasks: len(ts), MinAttempts: math.MaxInt}
	rates := make([]float64, len(ts))
	compiled := 0
	for i, t := range ts {
		a.Attempts += t.Attempts
		a.Successes += t.Passed
		compiled += t.Compiled
		a.MinAttempts = min(a.MinAttempts, t.Attempts)
		a.MaxAttempts = max(a.MaxAttempts, t.Attempts)
		a.CostUSD += t.CostUSD
		a.Tokens += t.Tokens
		a.AgentErrors += t.AgentErrors
		a.InfraErrors += t.InfraErrors
		rates[i] = t.PassRate
	}
	a.PassRate = mean(rates)
	a.CompileRate = float64(compiled) / float64(a.Attempts)
	var err error
	if len(ts) == 1 {
		a.PassRateCI = ts[0].PassRateCI
	} else if a.PassRateCI, err = BootstrapMean(rates, o.bootstrap()); err != nil {
		return a, err
	}
	if a.MaxAttempts == 1 {
		w, err := WilsonInterval(a.Successes, a.Tasks, o.Level)
		if err != nil {
			return a, err
		}
		j, err := JeffreysInterval(a.Successes, a.Tasks, o.Level)
		if err != nil {
			return a, err
		}
		a.Wilson, a.Jeffreys = &w, &j
	}
	for _, k := range o.Ks {
		if k > a.MinAttempts {
			continue
		}
		at, hat := make([]float64, len(ts)), make([]float64, len(ts))
		for i, t := range ts {
			at[i], _ = PassAtK(t.Attempts, t.Passed, k)
			hat[i], _ = PassHatK(t.Attempts, t.Passed, k)
		}
		mAt, mHat := KMetric{K: k, Value: mean(at)}, KMetric{K: k, Value: mean(hat)}
		if len(ts) > 1 {
			ciAt, err := BootstrapMean(at, o.bootstrap())
			if err != nil {
				return a, err
			}
			ciHat, err := BootstrapMean(hat, o.bootstrap())
			if err != nil {
				return a, err
			}
			mAt.CI, mHat.CI = &ciAt, &ciHat
		}
		a.PassAtK = append(a.PassAtK, mAt)
		a.PassHatK = append(a.PassHatK, mHat)
	}
	if a.Successes > 0 {
		c := a.CostUSD / float64(a.Successes)
		t := float64(a.Tokens) / float64(a.Successes)
		a.CostPerSuccess, a.TokensPerSuccess = &c, &t
	}
	return a, nil
}

func compare(base, cand []PerTaskStats, o StatsOptions) (Comparison, error) {
	c := Comparison{Baseline: base[0].Agent, Candidate: cand[0].Agent}
	cm := map[string]PerTaskStats{}
	for _, t := range cand {
		cm[t.TaskID] = t
	}
	bm := map[string]bool{}
	var br, cr []float64
	var bo, co []bool
	for _, b := range base {
		bm[b.TaskID] = true
		t, ok := cm[b.TaskID]
		if !ok {
			c.Unpaired = append(c.Unpaired, b.TaskID)
			continue
		}
		br, cr = append(br, b.PassRate), append(cr, t.PassRate)
		bo, co = append(bo, o.Outcome.of(b)), append(co, o.Outcome.of(t))
	}
	for _, t := range cand {
		if !bm[t.TaskID] {
			c.Unpaired = append(c.Unpaired, t.TaskID)
		}
	}
	sort.Strings(c.Unpaired)
	c.Tasks = len(br)
	if c.Tasks == 0 {
		return c, fmt.Errorf("bench: %s and %s share no tasks", c.Baseline, c.Candidate)
	}
	c.BaselineRate, c.CandidateRate = mean(br), mean(cr)
	c.Delta = c.CandidateRate - c.BaselineRate
	var err error
	c.DeltaCI, err = BootstrapTasks(c.Tasks, func(idx []int) float64 {
		s := 0.0
		for _, i := range idx {
			s += cr[i] - br[i]
		}
		return s / float64(len(idx))
	}, o.bootstrap())
	if err != nil {
		return c, err
	}
	if c.McNemar, err = McNemarExact(bo, co); err != nil {
		return c, err
	}
	if c.Permutation, err = PairedPermutationTest(br, cr, o.Permutation); err != nil {
		return c, err
	}
	c.PrimaryP = c.Permutation.P
	if o.Primary == "mcnemar" {
		c.PrimaryP = c.McNemar.P
	}
	return c, nil
}

func mean(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func pct(x float64) string { return fmt.Sprintf("%.1f%%", 100*x) }

func ivOrDash(iv *Interval) string {
	if iv == nil {
		return "–"
	}
	return iv.String()
}

func kList(ms []KMetric) string {
	if len(ms) == 0 {
		return "–"
	}
	parts := make([]string, len(ms))
	for i, m := range ms {
		parts[i] = fmt.Sprintf("k=%d: %s", m.K, pct(m.Value))
		if m.CI != nil {
			parts[i] += " " + m.CI.String()
		}
	}
	return strings.Join(parts, "; ")
}

func pvalue(p float64) string {
	if p < 0.0001 {
		return "<0.0001"
	}
	return fmt.Sprintf("%.4f", p)
}

func (r *StatsReport) Markdown() string {
	o := r.Options
	var b strings.Builder
	b.WriteString("## Small-n statistics\n\n")
	fmt.Fprintf(&b, "Intervals are %.0f%%. Headline pass rate is the mean of per-task pass rates with a task-level percentile bootstrap (%d resamples, seed %d). ",
		100*o.Level, o.BootstrapSamples, o.Seed)
	b.WriteString("Wilson and Jeffreys intervals are shown only when every task has exactly one attempt. pass@k is Chen et al.'s unbiased estimator; pass^k is τ-bench's.\n\n")
	price := o.PriceTableDate
	if price == "" {
		price = "not recorded"
	}
	fmt.Fprintf(&b, "Price table date: %s.\n\n", price)

	b.WriteString("### By agent and track\n\n")
	b.WriteString("| Agent | Group | Tasks | Attempts/task | Pass rate | CI (task bootstrap; Jeffreys if 1 task) | Wilson | Jeffreys | pass@k | pass^k | Compiled | Cost ($) | $/success | Tokens/success | Agent errors | Infra errors |\n")
	b.WriteString("|---|---|---:|---|---:|---|---|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, a := range r.Aggregates {
		apt := strconv.Itoa(a.MinAttempts)
		if a.MaxAttempts != a.MinAttempts {
			apt = fmt.Sprintf("%d–%d", a.MinAttempts, a.MaxAttempts)
		}
		cps, tps := "n/a", "n/a"
		if a.CostPerSuccess != nil {
			cps = fmt.Sprintf("%.4f", *a.CostPerSuccess)
			tps = fmt.Sprintf("%.0f", *a.TokensPerSuccess)
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s (%d/%d) | %s | %s | %s | %s | %s | %s | %.4f | %s | %s | %d | %d |\n",
			a.Agent, a.Group, a.Tasks, apt, pct(a.PassRate), a.Successes, a.Attempts, a.PassRateCI,
			ivOrDash(a.Wilson), ivOrDash(a.Jeffreys), kList(a.PassAtK), kList(a.PassHatK),
			pct(a.CompileRate), a.CostUSD, cps, tps, a.AgentErrors, a.InfraErrors)
	}

	if len(r.Comparisons) > 0 {
		fmt.Fprintf(&b, "\n### Paired comparisons against %s\n\n", o.Baseline)
		fmt.Fprintf(&b, "Primary test (pre-registered): **%s**. Holm–Bonferroni over %d comparison(s) at α = %.2f. McNemar binarizes each task by outcome %q.\n\n",
			o.Primary, len(r.Comparisons), o.Alpha, o.Outcome)
		b.WriteString("| Candidate | Paired tasks | Baseline | Candidate | Δ | Δ CI (bootstrap) | Permutation p | McNemar b/c | McNemar p | Holm p | Significant |\n")
		b.WriteString("|---|---:|---:|---:|---:|---|---:|---|---:|---:|---|\n")
		for _, c := range r.Comparisons {
			perm := pvalue(c.Permutation.P)
			if !c.Permutation.Exact {
				perm += " (MC)"
			}
			sig := "no"
			if c.Significant {
				sig = "yes"
			}
			fmt.Fprintf(&b, "| %s | %d | %s | %s | %+.1f pts | [%+.1f, %+.1f] | %s | %d/%d | %s | %s | %s |\n",
				c.Candidate, c.Tasks, pct(c.BaselineRate), pct(c.CandidateRate), 100*c.Delta,
				100*c.DeltaCI.Lo, 100*c.DeltaCI.Hi, perm, c.McNemar.BaselineOnly, c.McNemar.CandidateOnly,
				pvalue(c.McNemar.P), pvalue(c.HolmP), sig)
		}
		for _, c := range r.Comparisons {
			if len(c.Unpaired) > 0 {
				fmt.Fprintf(&b, "\n%s vs %s: %d unpaired task(s) left out: %s.\n", c.Candidate, c.Baseline, len(c.Unpaired), strings.Join(c.Unpaired, ", "))
			}
		}
	}

	if r.Condition != "" {
		fmt.Fprintf(&b, "\nThese statistics are for condition %s, over graded attempts only.\n", r.Condition)
	}
	b.WriteString("\n### Per task\n\n")
	b.WriteString("| Agent | Task | Track | Difficulty | Passed/attempts | Pass rate | Jeffreys CI | Compiled | Cost ($) | Tokens | Agent errors | Infra errors |\n")
	b.WriteString("|---|---|---|---|---:|---:|---|---:|---:|---:|---:|---:|\n")
	for _, t := range r.Tasks {
		diff := string(t.Difficulty)
		if diff == "" {
			diff = "–"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %d/%d | %s | %s | %d | %.4f | %d | %d | %d |\n",
			t.Agent, t.TaskID, t.Track, diff, t.Passed, t.Attempts, pct(t.PassRate), t.PassRateCI,
			t.Compiled, t.CostUSD, t.Tokens, t.AgentErrors, t.InfraErrors)
	}
	if r.Honesty != nil {
		b.WriteString("\n" + r.Honesty.Markdown())
		for _, c := range r.Honesty.Conditions[min(1, len(r.Honesty.Conditions)):] {
			if c.Stats != nil {
				fmt.Fprintf(&b, "\n## Statistics of condition %s\n\n%s", c.Condition.Key, strings.TrimSuffix(c.Stats.Markdown(), "\n"+Disclaimer+"\n"))
			}
		}
	}
	b.WriteString("\n" + Disclaimer + "\n")
	return b.String()
}

func (res *Results) WriteStats(dir string, o StatsOptions) (*StatsReport, error) {
	var rep *StatsReport
	if res.Honesty != nil {
		h, err := ComputeHonesty(res.Executions, res.Honesty.Run, o)
		if err != nil {
			return nil, err
		}
		res.Honesty = h
		rep = &StatsReport{Honesty: h}
		if len(h.Conditions) > 0 && h.Conditions[0].Stats != nil {
			first := *h.Conditions[0].Stats
			first.Honesty = h
			if len(h.Conditions) == 1 {
				first.Condition = ""
			}
			rep = &first
		} else if o2, err := o.withDefaults(); err == nil {
			rep.Options = o2
		}
	} else {
		var err error
		if rep, err = ComputeStats(res.Records, o); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	j, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "stats.json"), append(j, '\n'), 0o644); err != nil {
		return nil, err
	}
	return rep, os.WriteFile(filepath.Join(dir, "stats.md"), []byte(rep.Markdown()), 0o644)
}
