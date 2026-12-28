package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Summary struct {
	Agent              string        `json:"agent"`
	Group              string        `json:"group"`
	N                  int           `json:"n"`
	Compiled           int           `json:"compiled"`
	Passed             int           `json:"passed"`
	AccEXE             float64       `json:"acc_exe"`
	AccRES             float64       `json:"acc_res"`
	MeanRepair         float64       `json:"mean_repair_iterations"`
	MeanToolCalls      float64       `json:"mean_tool_calls"`
	Tokens             int64         `json:"tokens"`
	CostUSD            float64       `json:"cost_usd"`
	CostPerSuccess     *float64      `json:"cost_per_success_usd"`
	MeanWallTime       time.Duration `json:"mean_wall_time_ns"`
	HumanInterventions int           `json:"human_interventions"`
	AgentErrors        int           `json:"agent_errors"`
	InfraErrors        int           `json:"infra_errors"`
}

func Summarize(recs []Record) []Summary {
	var agents []string
	seen := map[string]bool{}
	for _, r := range recs {
		if !seen[r.Agent] {
			seen[r.Agent] = true
			agents = append(agents, r.Agent)
		}
	}
	var out []Summary
	for _, ag := range agents {
		var mine []Record
		for _, r := range recs {
			if r.Agent == ag {
				mine = append(mine, r)
			}
		}
		out = append(out, summarize(ag, "all", mine))
		for _, k := range []Kind{KindMasked, KindMissing, KindContamination} {
			if g := filter(mine, func(r Record) bool { return r.Kind == k }); len(g) > 0 {
				out = append(out, summarize(ag, "kind="+string(k), g))
			}
		}
		for _, d := range []Difficulty{Easy, Medium, Hard} {
			if g := filter(mine, func(r Record) bool { return r.Difficulty == d }); len(g) > 0 {
				out = append(out, summarize(ag, "difficulty="+string(d), g))
			}
		}
	}
	return out
}

func filter(rs []Record, keep func(Record) bool) []Record {
	var out []Record
	for _, r := range rs {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func summarize(agent, group string, rs []Record) Summary {
	s := Summary{Agent: agent, Group: group, N: len(rs)}
	var repair, tools int
	var wall time.Duration
	for _, r := range rs {
		if r.Verdict.Compiled {
			s.Compiled++
		}
		if r.Verdict.Passed {
			s.Passed++
		}
		repair += r.Attempt.RepairIterations
		tools += r.Attempt.ToolCalls
		wall += r.Attempt.WallTime
		s.Tokens += r.Attempt.Tokens.Total()
		s.CostUSD += r.Attempt.CostUSD
		s.HumanInterventions += r.Attempt.HumanInterventions
		if r.Attempt.Err != "" {
			s.AgentErrors++
		}
		if r.InfraErr != "" {
			s.InfraErrors++
		}
	}
	if s.N > 0 {
		n := float64(s.N)
		s.AccEXE = 100 * float64(s.Compiled) / n
		s.AccRES = 100 * float64(s.Passed) / n
		s.MeanRepair = float64(repair) / n
		s.MeanToolCalls = float64(tools) / n
		s.MeanWallTime = wall / time.Duration(s.N)
	}
	if s.Passed > 0 {
		c := s.CostUSD / float64(s.Passed)
		s.CostPerSuccess = &c
	}
	return s
}

type Results struct {
	Suites     []string       `json:"suites"`
	Oracle     *Oracle        `json:"oracle,omitempty"`
	Records    []Record       `json:"records"`
	Summaries  []Summary      `json:"summaries"`
	Executions []Record       `json:"-"`
	Honesty    *HonestyReport `json:"honesty,omitempty"`
}

const Disclaimer = "Numbers are measured by kcook's own harness on its own task suite. They are not, and are not comparable to, the DBCooker paper's results."

func (res *Results) Markdown() string {
	var b strings.Builder
	b.WriteString("| Agent | Group | N | Acc_EXE | Acc_RES | Repair iters (mean) | Tool calls (mean) | Tokens | Cost ($) | $/success | Wall time (mean) | Human interventions | Agent errors | Infra errors |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range res.Summaries {
		cps := "n/a"
		if s.CostPerSuccess != nil {
			cps = fmt.Sprintf("%.4f", *s.CostPerSuccess)
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %.2f%% (%d) | %.2f%% (%d) | %.2f | %.2f | %d | %.4f | %s | %s | %d | %d | %d |\n",
			s.Agent, s.Group, s.N, s.AccEXE, s.Compiled, s.AccRES, s.Passed,
			s.MeanRepair, s.MeanToolCalls, s.Tokens, s.CostUSD, cps,
			s.MeanWallTime.Round(time.Millisecond), s.HumanInterventions, s.AgentErrors, s.InfraErrors)
	}
	if res.Honesty != nil {
		b.WriteString("\nThe table above is every final attempt as validated (invalid ones included); the pass rates to quote are the graded ones below.\n\n")
		b.WriteString(res.Honesty.Markdown())
	}
	b.WriteString("\n" + Disclaimer + "\n")
	return b.String()
}

func NewScheduledResults(suites []string, oracle *Oracle, out *ScheduleOutcome, info RunInfo, o StatsOptions) (*Results, error) {
	res := NewResults(suites, oracle, out.Records)
	res.Executions = out.Executions
	info.Status, info.Detail, info.Missing, info.Order = out.Status, out.Detail, out.Missing, out.Order
	if info.Schedule == "" {
		info.Schedule = "round-robin"
	}
	h, err := ComputeHonesty(out.Executions, info, o)
	if err != nil {
		return nil, err
	}
	res.Honesty = h
	return res, nil
}

func NewResults(suites []string, oracle *Oracle, recs []Record) *Results {
	return &Results{Suites: slices.Sorted(slices.Values(suites)), Oracle: oracle, Records: recs, Summaries: Summarize(recs)}
}

func (res *Results) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	j, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "results.json"), append(j, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "results.md"), []byte(res.Markdown()), 0o644)
}
