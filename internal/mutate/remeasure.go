package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/bench"
)

func MutantsFromCorpus(c *Corpus, dir string, srcs map[string][]byte) ([]Mutant, error) {
	var out []Mutant
	for _, e := range c.Mutants {
		src, ok := srcs[e.File]
		if !ok {
			return nil, fmt.Errorf("%s: no source for %s", e.ID, e.File)
		}
		start, err := lineColOffset(src, e.Line, e.Col)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.ID, err)
		}
		end := start + len(e.Original)
		if end > len(src) || string(src[start:end]) != e.Original {
			return nil, fmt.Errorf("%s: original text not found at %s:%d:%d", e.ID, e.File, e.Line, e.Col)
		}
		m := Mutant{
			ID: e.ID, Task: e.Task, Function: e.Function, Callback: e.Callback, File: e.File,
			Operator: e.Operator, Line: e.Line, Col: e.Col, Original: e.Original, Mutated: e.Mutated, start: start, end: end,
		}
		stored, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(e.Diff)))
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(stored, []byte(m.Diff(src))) {
			return nil, fmt.Errorf("%s: stored diff %s differs from the entry's edit", e.ID, e.Diff)
		}
		out = append(out, m)
	}
	return out, nil
}

func lineColOffset(src []byte, line, col int) (int, error) {
	if line < 1 || col < 1 {
		return 0, fmt.Errorf("bad position %d:%d", line, col)
	}
	off := 0
	for l := 1; l < line; l++ {
		i := bytes.IndexByte(src[off:], '\n')
		if i < 0 {
			return 0, fmt.Errorf("line %d beyond end of file", line)
		}
		off += i + 1
	}
	return off + col - 1, nil
}

type RemeasureChange struct {
	ID       string `json:"id"`
	Before   string `json:"before"`
	After    string `json:"after"`
	KilledBy []int  `json:"killed_by,omitempty"`
	KillKind string `json:"kill_kind,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type RemeasureFunction struct {
	Task         string `json:"task"`
	Function     string `json:"function"`
	Compiling    int    `json:"compiling"`
	KilledBefore int    `json:"killed_before"`
	KilledAfter  int    `json:"killed_after"`
	Tests        int    `json:"tests"`
}

type RemeasureReport struct {
	SQLiteVersion  string              `json:"sqlite_version"`
	Compiling      int                 `json:"compiling"`
	Equivalent     int                 `json:"equivalent"`
	KilledBefore   int                 `json:"killed_before"`
	KilledAfter    int                 `json:"killed_after"`
	ScoreBefore    float64             `json:"score_before"`
	ScoreAfter     float64             `json:"score_after"`
	ScoreNEBefore  float64             `json:"score_non_equivalent_before"`
	ScoreNEAfter   float64             `json:"score_non_equivalent_after"`
	Functions      []RemeasureFunction `json:"functions"`
	NewlyKilled    []RemeasureChange   `json:"newly_killed"`
	NoLongerKilled []RemeasureChange   `json:"no_longer_killed"`
	Baseline       []BaselineFailure   `json:"baseline_failures"`
	CompileChanged []string            `json:"compile_changed,omitempty"`
}

func Remeasure(ctx context.Context, cfg Config, dir string, tasks []bench.Task) (*RemeasureReport, error) {
	c, err := Load(dir)
	if err != nil {
		return nil, err
	}
	byID := map[string]bench.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	srcs, err := readSources(cfg.Src, tasks)
	if err != nil {
		return nil, err
	}
	for _, e := range c.Mutants {
		if _, ok := byID[e.Task]; !ok {
			return nil, fmt.Errorf("%s: task %s not given", e.ID, e.Task)
		}
	}
	ms, err := MutantsFromCorpus(c, dir, srcs)
	if err != nil {
		return nil, err
	}
	cfg.NoTCE = true
	res, base, err := Evaluate(ctx, cfg, byID, srcs, ms)
	if err != nil {
		return nil, err
	}
	rep := &RemeasureReport{SQLiteVersion: base.SQLiteVersion, Baseline: base.Failures}
	fn := map[string]*RemeasureFunction{}
	var order []string
	for i, e := range c.Mutants {
		r := res[i]
		f := fn[e.Task]
		if f == nil {
			f = &RemeasureFunction{Task: e.Task, Function: e.Function, Tests: len(byID[e.Task].Tests)}
			fn[e.Task] = f
			order = append(order, e.Task)
		}
		if !r.Compiles {
			rep.CompileChanged = append(rep.CompileChanged, fmt.Sprintf("%s: %s: %s", e.ID, r.CompileStage, r.CompileError))
			continue
		}
		rep.Compiling++
		f.Compiling++
		if e.Equivalent {
			rep.Equivalent++
		}
		after := r.Bench == Killed
		if e.BenchKilled {
			rep.KilledBefore++
			f.KilledBefore++
		}
		if after {
			rep.KilledAfter++
			f.KilledAfter++
		}
		ch := RemeasureChange{ID: e.ID, Before: e.Status, After: string(r.Bench), KilledBy: r.KilledBy, KillKind: r.KillKind, Detail: r.KillDetail}
		switch {
		case after && !e.BenchKilled:
			rep.NewlyKilled = append(rep.NewlyKilled, ch)
		case !after && e.BenchKilled:
			rep.NoLongerKilled = append(rep.NoLongerKilled, ch)
		}
	}
	for _, k := range order {
		rep.Functions = append(rep.Functions, *fn[k])
	}
	if rep.Compiling > 0 {
		rep.ScoreBefore = round3(float64(rep.KilledBefore) / float64(rep.Compiling))
		rep.ScoreAfter = round3(float64(rep.KilledAfter) / float64(rep.Compiling))
	}
	if n := rep.Compiling - rep.Equivalent; n > 0 {
		rep.ScoreNEBefore = round3(float64(rep.KilledBefore) / float64(n))
		rep.ScoreNEAfter = round3(float64(rep.KilledAfter) / float64(n))
	}
	if rep.Baseline == nil {
		rep.Baseline = []BaselineFailure{}
	}
	return rep, nil
}

func (r *RemeasureReport) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Bench mutation score, re-measured\n\nSQLite %s. Mutants: the %d compiling mutants of corpus.json, rebuilt from their stored diffs (TCE not re-run; %d are TCE-equivalent).\n\n", r.SQLiteVersion, r.Compiling, r.Equivalent)
	b.WriteString("| | killed | score | score (non-equivalent) |\n|---|---|---|---|\n")
	fmt.Fprintf(&b, "| before (corpus.json) | %d | %.3f | %.3f |\n| after (current bench cases) | %d | %.3f | %.3f |\n\n", r.KilledBefore, r.ScoreBefore, r.ScoreNEBefore, r.KilledAfter, r.ScoreAfter, r.ScoreNEAfter)
	b.WriteString("| function | tests | compiling | killed before | killed after |\n|---|---|---|---|---|\n")
	fs := slices.Clone(r.Functions)
	slices.SortStableFunc(fs, func(a, b RemeasureFunction) int { return strings.Compare(a.Function, b.Function) })
	for _, f := range fs {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d |\n", f.Function, f.Tests, f.Compiling, f.KilledBefore, f.KilledAfter)
	}
	fmt.Fprintf(&b, "\nNewly killed: %d. No longer killed: %d. Baseline failures: %d.\n", len(r.NewlyKilled), len(r.NoLongerKilled), len(r.Baseline))
	if len(r.NewlyKilled) > 0 {
		b.WriteString("\n<details><summary>Newly killed</summary>\n\n")
		for _, c := range r.NewlyKilled {
			fmt.Fprintf(&b, "- `%s` (%s): %s\n", c.ID, c.KillKind, strings.ReplaceAll(c.Detail, "\n", " "))
		}
		b.WriteString("\n</details>\n")
	}
	for _, c := range r.NoLongerKilled {
		fmt.Fprintf(&b, "- NO LONGER KILLED `%s`\n", c.ID)
	}
	return b.String()
}

func (r *RemeasureReport) Problems() []string {
	var out []string
	if len(r.Baseline) > 0 {
		out = append(out, fmt.Sprintf("bench cases fail on the unmutated build: %+v", r.Baseline))
	}
	if len(r.NoLongerKilled) > 0 {
		out = append(out, fmt.Sprintf("%d mutants are no longer killed (cases were only added)", len(r.NoLongerKilled)))
	}
	if len(r.CompileChanged) > 0 {
		out = append(out, fmt.Sprintf("mutants no longer compile: %v", r.CompileChanged))
	}
	return out
}

func (r *RemeasureReport) WriteFiles(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	j, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "remeasure.json"), append(j, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "remeasure.md"), []byte(r.Markdown()), 0o644)
}
