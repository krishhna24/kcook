package mutate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/reforacle"
)

func TestTaskShapes(t *testing.T) {
	tasks, err := LoadTasks(suitePath, []string{"masked-sum", "masked-char", "masked-trim", "masked-json_extract"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, task := range tasks {
		var parts []string
		for _, s := range TaskShapes(task) {
			parts = append(parts, s.SQLName+"/"+strconv.Itoa(s.NArg)+map[bool]string{true: "A", false: ""}[s.Aggregate]+map[bool]string{true: "I", false: ""}[s.Inverse]+map[bool]string{true: "D", false: ""}[s.Deterministic])
		}
		got[task.ID] = strings.Join(parts, " ")
	}
	want := map[string]string{
		"masked-sum":          "sum/1AI total/1AI avg/1AI",
		"masked-char":         "char/-1D",
		"masked-trim":         "ltrim/1D ltrim/2D rtrim/1D rtrim/2D trim/1D trim/2D",
		"masked-json_extract": "json_extract/-1D jsonb_extract/-1D ->/2D ->>/2D",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: shapes %q, want %q", k, got[k], w)
		}
	}
}

func TestBoundaryRefInputs(t *testing.T) {
	tasks, err := LoadTasks(suitePath, []string{"masked-abs", "masked-sum"})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		for _, fs := range TaskShapes(task) {
			ins := BoundaryRefInputs(fs)
			if len(ins) < 50 {
				t.Errorf("%s: only %d inputs", fs.SQLName, len(ins))
			}
			seen := map[string]bool{}
			for _, in := range ins {
				if seen[in.SQL] {
					t.Errorf("%s: duplicate input %s", fs.SQLName, in.SQL)
				}
				seen[in.SQL] = true
				if strings.Contains(in.SQL, "zeroblob(1000000)") || strings.Contains(in.SQL, "abs(-9223372036854775808)") || strings.HasSuffix(in.SQL, ";") {
					t.Errorf("%s: unwanted input %s", fs.SQLName, in.SQL)
				}
				if !strings.HasPrefix(in.SQL, "SELECT ") {
					t.Errorf("%s: not a SELECT: %s", fs.SQLName, in.SQL)
				}
			}
		}
	}
}

func TestSelectPowerMutants(t *testing.T) {
	c := loadCorpus(t)
	s1, k1 := SelectPowerMutants(c, 60, 1)
	s2, k2 := SelectPowerMutants(c, 60, 1)
	if len(s1) != c.Total.Survived || len(k1) != 60 {
		t.Fatalf("%d survivors, %d sampled", len(s1), len(k1))
	}
	for i := range k1 {
		if k1[i].ID != k2[i].ID || !k1[i].BenchKilled {
			t.Fatalf("sample not deterministic or not bench-killed at %d", i)
		}
	}
	for i := range s1 {
		if s1[i].ID != s2[i].ID || s1[i].BenchKilled {
			t.Fatal("survivors wrong")
		}
	}
}

func TestPowerReportConsistent(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(corpusDir, "power.json"))
	if os.IsNotExist(err) {
		t.Skip("no power.json")
	}
	if err != nil {
		t.Fatal(err)
	}
	var r PowerReport
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	md := r.Markdown()
	if os.Getenv("KCOOK_MUTATE_POWER_RENDER") == "1" {
		r.DiscountFalsePositives()
		if err := WritePower(corpusDir, &r); err != nil {
			t.Fatal(err)
		}
		md = r.Markdown()
	}
	old, err := os.ReadFile(filepath.Join(corpusDir, "power.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(old) != md {
		t.Error("power.md is not the rendering of power.json (KCOOK_MUTATE_POWER_RENDER=1 rewrites it)")
	}
	c := loadCorpus(t)
	byID := map[string]Entry{}
	for _, e := range c.Mutants {
		byID[e.ID] = e
	}
	for _, m := range r.Mutants {
		e, ok := byID[m.ID]
		if !ok {
			t.Errorf("%s: not in the corpus", m.ID)
			continue
		}
		if (m.Group == "survivor") == e.BenchKilled {
			t.Errorf("%s: group %s but bench_killed %v", m.ID, m.Group, e.BenchKilled)
		}
		if m.BuildError != "" {
			t.Errorf("%s: build error %s", m.ID, m.BuildError)
		}
	}
	for _, m := range r.Unmutated {
		for _, o := range m.KilledBy {
			if KnownFalsePositives[m.Task+"/"+o] == "" {
				t.Errorf("unexplained false positive on the unmutated %s: %s: %s", m.Task, o, m.Oracles[o].Detail)
			}
		}
	}
	for _, m := range r.Mutants {
		if m.Group == "survivor" && len(m.KilledBy) == 0 && PowerJudgements[m.ID].Verdict == "" {
			t.Errorf("%s: no oracle kills it and it has no judgement", m.ID)
		}
	}
	for id := range PowerJudgements {
		found := false
		for _, m := range r.Mutants {
			if m.ID == id && m.Group == "survivor" && len(m.KilledBy) == 0 {
				found = true
			}
		}
		if !found {
			t.Errorf("judgement for %s, which is not a survivor every oracle misses", id)
		}
	}
}

func TestPower(t *testing.T) {
	if os.Getenv("KCOOK_MUTATE_POWER") != "1" {
		t.Skip("set KCOOK_MUTATE_POWER=1 (and KCOOK_SQLITE_SRC) to measure oracle power")
	}
	src := sqliteSrc(t)
	root, err := reforacle.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	duck, ok := reforacle.DuckDBBin(root)
	if !ok {
		t.Skipf("DuckDB CLI not found at %s", duck)
	}
	work := os.Getenv("KCOOK_POWER_WORKDIR")
	if work == "" {
		work = filepath.Join(root, ".kcook", "power-work")
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if os.Getenv("KCOOK_POWER_KEEP") == "1" {
			return
		}
		if err := os.RemoveAll(work); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("KCOOK_CACHE_DIR", filepath.Join(work, "cache"))
	cfg := PowerConfig{
		Src: src, WorkDir: work, CorpusDir: corpusDir, Suite: suitePath, DuckDB: duck,
		Mapping: filepath.Join(root, "testdata", "reforacle", "mapping.json"), Seed: 1, Sample: 60, Logf: t.Logf,
	}
	if v := os.Getenv("KCOOK_POWER_IDS"); v != "" {
		cfg.IDs = strings.Split(v, ",")
	}
	if v := os.Getenv("KCOOK_POWER_WORKERS"); v != "" {
		if cfg.Workers, err = strconv.Atoi(v); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	rep, err := Power(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	out := corpusDir
	if v := os.Getenv("KCOOK_POWER_OUT"); v != "" {
		out = v
	}
	if err := WritePower(out, rep); err != nil {
		t.Fatal(err)
	}
	t.Logf("done in %s\n%s", time.Since(start).Round(time.Second), rep.Markdown())
	for _, m := range rep.Unmutated {
		for _, o := range m.KilledBy {
			if KnownFalsePositives[m.Task+"/"+o] != "" {
				t.Logf("known false positive on the unmutated %s: %s", m.Task, o)
			}
		}
	}
	for _, p := range rep.Problems() {
		t.Error(p)
	}
}
