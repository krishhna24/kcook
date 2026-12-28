package bench

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func rec(agent, task string, kind Kind, passed bool, cost float64, tokens int64) Record {
	return Record{
		Agent: agent, TaskID: task, Kind: kind,
		Attempt: Attempt{CostUSD: cost, Tokens: Tokens{Input: tokens}},
		Verdict: Verdict{Compiled: passed, Passed: passed},
	}
}

func statsFixture() []Record {
	var rs []Record
	counts := map[string][4]int{"base": {5, 0, 2, 1}, "kcook": {5, 3, 4, 1}}
	kinds := [4]Kind{KindMasked, KindMasked, KindContamination, KindMissing}
	for _, ag := range []string{"base", "kcook"} {
		for i, id := range []string{"t1", "t2", "t3", "t4"} {
			for a := range 5 {
				rs = append(rs, rec(ag, id, kinds[i], a < counts[ag][i], 0.01, 100))
			}
		}
	}
	return rs
}

func TestComputeStats(t *testing.T) {
	rep, err := ComputeStats(statsFixture(), StatsOptions{Baseline: "base", Seed: 1, BootstrapSamples: 2000, PriceTableDate: "2026-12-01"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Tasks) != 8 || rep.Tasks[2].Track != TrackPostCutoff || rep.Tasks[3].Track != TrackMissing {
		t.Fatalf("tasks = %+v", rep.Tasks)
	}
	groups := []string{}
	for _, a := range rep.Aggregates {
		if a.Agent == "kcook" {
			groups = append(groups, a.Group)
		}
	}
	if strings.Join(groups, ",") != "all,track=masked,track=post-cutoff,track=missing" {
		t.Errorf("groups = %v", groups)
	}
	all := rep.Aggregates[0]
	if all.Agent != "base" || all.Tasks != 4 || all.Attempts != 20 || all.Successes != 8 {
		t.Fatalf("aggregate = %+v", all)
	}
	near(t, "pass rate", all.PassRate, (1+0+0.4+0.2)/4, 1e-15)
	if all.Wilson != nil || all.Jeffreys != nil {
		t.Error("Wilson/Jeffreys must be omitted with several attempts per task")
	}
	if len(all.PassAtK) != 2 || all.PassAtK[1].K != 5 {
		t.Fatalf("pass@k = %+v", all.PassAtK)
	}
	near(t, "pass@5", all.PassAtK[1].Value, 0.75, 1e-15)
	near(t, "pass^5", all.PassHatK[1].Value, 0.25, 1e-15)
	near(t, "$/success", *all.CostPerSuccess, 0.20/8, 1e-15)
	near(t, "tokens/success", *all.TokensPerSuccess, 2000.0/8, 1e-12)

	for _, a := range rep.Aggregates {
		if a.Agent == "base" && a.Group == "track=post-cutoff" {
			j, _ := JeffreysInterval(2, 5, 0.95)
			if a.PassRateCI != j || a.PassAtK[0].CI != nil {
				t.Errorf("one-task group = %+v", a)
			}
		}
	}
	if all.PassAtK[0].CI == nil {
		t.Error("multi-task group: want a pass@k CI")
	}

	if len(rep.Comparisons) != 1 {
		t.Fatalf("comparisons = %+v", rep.Comparisons)
	}
	c := rep.Comparisons[0]
	near(t, "delta", c.Delta, (0+0.6+0.4+0)/4, 1e-15)
	if c.Permutation.NonZero != 2 || !c.Permutation.Exact {
		t.Errorf("permutation = %+v", c.Permutation)
	}
	near(t, "perm p", c.Permutation.P, 0.5, 1e-15)
	if c.McNemar.CandidateOnly != 2 || c.McNemar.BaselineOnly != 0 {
		t.Errorf("mcnemar = %+v", c.McNemar)
	}
	near(t, "mcnemar p", c.McNemar.P, 0.5, 1e-15)
	near(t, "holm (family of 1)", c.HolmP, c.PrimaryP, 0)
	if c.Significant {
		t.Error("n=4 cannot be significant here")
	}

	rep2, _ := ComputeStats(statsFixture(), StatsOptions{Baseline: "base", Seed: 1, BootstrapSamples: 2000, PriceTableDate: "2026-12-01"})
	j1, _ := json.Marshal(rep)
	j2, _ := json.Marshal(rep2)
	if string(j1) != string(j2) {
		t.Error("same options gave different reports")
	}

	md := rep.Markdown()
	for _, want := range []string{
		"Price table date: 2026-12-01", "| kcook | track=post-cutoff |", "Primary test (pre-registered): **permutation**",
		"| base | t3 | post-cutoff | – | 2/5 | 40.0% |", Disclaimer,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestComputeStatsSingleAttempt(t *testing.T) {
	var rs []Record
	for i := range 10 {
		rs = append(rs, rec("a", "t"+string(rune('0'+i)), KindMasked, i < 2, 0, 0))
	}
	rep, err := ComputeStats(rs, StatsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a := rep.Aggregates[0]
	if a.Wilson == nil || a.Jeffreys == nil {
		t.Fatal("one attempt per task: want Wilson and Jeffreys")
	}
	near(t, "wilson lo", a.Wilson.Lo, 0.0566821515, 1e-9)
	near(t, "jeffreys hi", a.Jeffreys.Hi, 0.50277450, 2e-6)
	if len(a.PassAtK) != 1 || a.PassAtK[0].K != 1 {
		t.Errorf("only k <= 1 is defined: %+v", a.PassAtK)
	}
	if a.CostPerSuccess == nil || *a.CostPerSuccess != 0 {
		t.Errorf("free successes: $/success = %v", a.CostPerSuccess)
	}

	none, _ := ComputeStats([]Record{rec("a", "x", KindMasked, false, 1, 1)}, StatsOptions{})
	if none.Aggregates[0].CostPerSuccess != nil {
		t.Error("no success: $/success must be nil")
	}
}

func TestComputeStatsErrors(t *testing.T) {
	rs := statsFixture()
	if _, err := ComputeStats(rs, StatsOptions{Baseline: "nobody"}); err == nil {
		t.Error("unknown baseline: want error")
	}
	if _, err := ComputeStats(rs, StatsOptions{Primary: "t-test"}); err == nil {
		t.Error("unknown primary: want error")
	}
	if _, err := ComputeStats(rs, StatsOptions{Ks: []int{0}}); err == nil {
		t.Error("k=0: want error")
	}
	bad := append(slices.Clone(rs), rec("base", "t1", KindMissing, true, 0, 0))
	if _, err := ComputeStats(bad, StatsOptions{}); err == nil {
		t.Error("task with two kinds: want error")
	}
	extra := append(statsFixture(), rec("kcook", "t9", KindMasked, true, 0, 0))
	rep, err := ComputeStats(extra, StatsOptions{Baseline: "base", BootstrapSamples: 100})
	if err != nil {
		t.Fatal(err)
	}
	if u := rep.Comparisons[0].Unpaired; len(u) != 1 || u[0] != "t9" {
		t.Errorf("unpaired = %v", u)
	}
	three := statsFixture()
	for _, r := range statsFixture() {
		if r.Agent == "kcook" {
			r.Agent = "kcook-nomem"
			three = append(three, r)
		}
	}
	rep, _ = ComputeStats(three, StatsOptions{Baseline: "base", BootstrapSamples: 100})
	if len(rep.Comparisons) != 2 {
		t.Fatalf("comparisons = %d", len(rep.Comparisons))
	}
	near(t, "holm 2", rep.Comparisons[0].HolmP, math.Min(1, 2*rep.Comparisons[0].PrimaryP), 1e-15)
}

func TestWriteStats(t *testing.T) {
	dir := t.TempDir()
	res := NewResults([]string{"s"}, nil, statsFixture())
	rep, err := res.WriteStats(dir, StatsOptions{Baseline: "base", BootstrapSamples: 200})
	if err != nil {
		t.Fatal(err)
	}
	j, err := os.ReadFile(filepath.Join(dir, "stats.json"))
	if err != nil {
		t.Fatal(err)
	}
	var back StatsReport
	if err := json.Unmarshal(j, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Tasks) != len(rep.Tasks) || back.Options.Primary != "permutation" {
		t.Errorf("round trip = %+v", back.Options)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "stats.md"))
	if string(md) != rep.Markdown() {
		t.Error("stats.md differs from Markdown()")
	}
}
