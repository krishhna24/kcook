package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/krishhna24/kcook/internal/bench"
)

var DefaultTasks = []string{
	"masked-abs", "masked-sign", "masked-hex", "masked-upper", "masked-round", "masked-octet_length", "masked-unixepoch",
	"masked-instr", "masked-char", "masked-trim", "masked-replace", "masked-unhex", "masked-json_array_length", "masked-json_quote",
	"masked-substr", "masked-sum", "masked-group_concat", "masked-timediff", "masked-json_extract",
}

const DefaultPerOp = 8

type Entry struct {
	ID          string   `json:"id"`
	Task        string   `json:"task"`
	Function    string   `json:"function"`
	Difficulty  string   `json:"difficulty"`
	Callback    string   `json:"callback"`
	Operator    Operator `json:"operator"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
	Col         int      `json:"col"`
	Original    string   `json:"original"`
	Mutated     string   `json:"mutated"`
	Diff        string   `json:"diff"`
	Compiles    bool     `json:"compiles"`
	BenchKilled bool     `json:"bench_killed"`
	Status      string   `json:"status"`
	KilledBy    []int    `json:"killed_by,omitempty"`
	KillKind    string   `json:"kill_kind,omitempty"`
	KillDetail  string   `json:"kill_detail,omitempty"`
	Equivalent  bool     `json:"equivalent,omitempty"`
	DuplicateOf string   `json:"duplicate_of,omitempty"`
}

type Rejected struct {
	ID       string   `json:"id"`
	Operator Operator `json:"operator"`
	Location string   `json:"location"`
	Stage    string   `json:"stage"`
	Error    string   `json:"error"`
}

type Summary struct {
	Task               string  `json:"task,omitempty"`
	Function           string  `json:"function,omitempty"`
	Difficulty         string  `json:"difficulty,omitempty"`
	Candidates         int     `json:"candidates"`
	Generated          int     `json:"generated"`
	Compiling          int     `json:"compiling"`
	Killed             int     `json:"killed"`
	Survived           int     `json:"survived"`
	Equivalent         int     `json:"equivalent"`
	Duplicates         int     `json:"duplicates"`
	Score              float64 `json:"score"`
	ScoreNonEquivalent float64 `json:"score_non_equivalent"`
}

type Corpus struct {
	SourceVersion string            `json:"source_version"`
	SourceID      string            `json:"source_id"`
	Build         string            `json:"build"`
	PerOperator   int               `json:"per_operator_cap"`
	Operators     []OperatorDoc     `json:"operators"`
	Baseline      []BaselineFailure `json:"baseline_failures"`
	Total         Summary           `json:"total"`
	Functions     []Summary         `json:"functions"`
	Mutants       []Entry           `json:"mutants"`
	Rejected      []Rejected        `json:"rejected"`
}

func LoadTasks(suitePath string, ids []string) ([]bench.Task, error) {
	s, err := bench.LoadSuite(suitePath)
	if err != nil {
		return nil, err
	}
	byID := map[string]bench.Task{}
	for _, t := range s.Tasks {
		byID[t.ID] = t
	}
	var out []bench.Task
	for _, id := range ids {
		t, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("no task %s in %s", id, suitePath)
		}
		out = append(out, t)
	}
	return out, nil
}

type Plan struct {
	Tasks      []bench.Task
	Srcs       map[string][]byte
	Candidates map[string]int
	Mutants    []Mutant
}

func readSources(src string, tasks []bench.Task) (map[string][]byte, error) {
	srcs := map[string][]byte{}
	for _, t := range tasks {
		if _, ok := srcs[t.Mask.File]; ok {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(t.Mask.File)))
		if err != nil {
			return nil, err
		}
		srcs[t.Mask.File] = b
	}
	return srcs, nil
}

func MakePlan(src string, tasks []bench.Task, perOp int) (*Plan, error) {
	srcs, err := readSources(src, tasks)
	if err != nil {
		return nil, err
	}
	p := &Plan{Tasks: tasks, Srcs: srcs, Candidates: map[string]int{}}
	for _, t := range tasks {
		ms, err := Generate(t, srcs[t.Mask.File])
		if err != nil {
			return nil, err
		}
		p.Candidates[t.ID] = len(ms)
		p.Mutants = append(p.Mutants, Select(ms, perOp)...)
	}
	return p, nil
}

func Build(ctx context.Context, cfg Config, p *Plan, perOp int) (*Corpus, error) {
	tasks := map[string]bench.Task{}
	for _, t := range p.Tasks {
		tasks[t.ID] = t
	}
	res, base, err := Evaluate(ctx, cfg, tasks, p.Srcs, p.Mutants)
	if err != nil {
		return nil, err
	}
	c := &Corpus{
		SourceVersion: base.SQLiteVersion, SourceID: base.SourceID,
		Build:       "configure --dev; make sqlite3d (separate objects, SQLITE_DEBUG on); L1 = validate syntax stage (cc -fsyntax-only, strict -Werror flags)",
		PerOperator: perOp, Operators: OperatorDocs, Baseline: base.Failures,
		Mutants: []Entry{}, Rejected: []Rejected{},
	}
	if c.Baseline == nil {
		c.Baseline = []BaselineFailure{}
	}
	for i, m := range p.Mutants {
		r := res[i]
		if !r.Compiles {
			c.Rejected = append(c.Rejected, Rejected{ID: m.ID, Operator: m.Operator, Location: m.Location(), Stage: r.CompileStage, Error: r.CompileError})
			continue
		}
		c.Mutants = append(c.Mutants, Entry{
			ID: m.ID, Task: m.Task, Function: m.Function, Difficulty: string(tasks[m.Task].Difficulty),
			Callback: m.Callback, Operator: m.Operator, File: m.File, Line: m.Line, Col: m.Col,
			Original: m.Original, Mutated: m.Mutated, Diff: DiffPath(m.ID), Compiles: true,
			BenchKilled: r.Bench == Killed, Status: string(r.Bench), KilledBy: r.KilledBy,
			KillKind: r.KillKind, KillDetail: r.KillDetail, Equivalent: r.Equivalent, DuplicateOf: r.DuplicateOf,
		})
	}
	c.Summarize(p)
	return c, nil
}

func (c *Corpus) Summarize(p *Plan) {
	by := map[string]*Summary{}
	var order []string
	get := func(task, fn, diff string) *Summary {
		s, ok := by[task]
		if !ok {
			s = &Summary{Task: task, Function: fn, Difficulty: diff}
			by[task] = s
			order = append(order, task)
		}
		return s
	}
	for _, t := range p.Tasks {
		get(t.ID, t.SQLName, string(t.Difficulty)).Candidates = p.Candidates[t.ID]
	}
	for _, m := range p.Mutants {
		by[m.Task].Generated++
	}
	for _, e := range c.Mutants {
		s := by[e.Task]
		s.Compiling++
		if e.BenchKilled {
			s.Killed++
		} else {
			s.Survived++
		}
		if e.Equivalent {
			s.Equivalent++
		}
		if e.DuplicateOf != "" {
			s.Duplicates++
		}
	}
	c.Functions = nil
	c.Total = Summary{}
	for _, k := range order {
		s := by[k]
		s.score()
		c.Functions = append(c.Functions, *s)
		c.Total.Candidates += s.Candidates
		c.Total.Generated += s.Generated
		c.Total.Compiling += s.Compiling
		c.Total.Killed += s.Killed
		c.Total.Survived += s.Survived
		c.Total.Equivalent += s.Equivalent
		c.Total.Duplicates += s.Duplicates
	}
	c.Total.score()
}

func (s *Summary) score() {
	s.Score, s.ScoreNonEquivalent = 0, 0
	if s.Compiling > 0 {
		s.Score = round3(float64(s.Killed) / float64(s.Compiling))
	}
	if n := s.Compiling - s.Equivalent; n > 0 {
		s.ScoreNonEquivalent = round3(float64(s.Killed) / float64(n))
	}
}

func round3(x float64) float64 { return float64(int(x*1000+0.5)) / 1000 }

func DiffPath(id string) string { return "diffs/" + id + ".diff" }

func Write(dir string, c *Corpus, p *Plan) error {
	if err := os.MkdirAll(filepath.Join(dir, "diffs"), 0o755); err != nil {
		return err
	}
	byID := map[string]Mutant{}
	for _, m := range p.Mutants {
		byID[m.ID] = m
	}
	keep := map[string]bool{}
	for _, e := range c.Mutants {
		m := byID[e.ID]
		keep[filepath.Base(e.Diff)] = true
		if err := writeIfChanged(filepath.Join(dir, filepath.FromSlash(e.Diff)), []byte(m.Diff(p.Srcs[m.File]))); err != nil {
			return err
		}
	}
	old, _ := filepath.Glob(filepath.Join(dir, "diffs", "*.diff"))
	for _, f := range old {
		if !keep[filepath.Base(f)] {
			if err := os.Remove(f); err != nil {
				return err
			}
		}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeIfChanged(filepath.Join(dir, "corpus.json"), append(b, '\n'))
}

func writeIfChanged(path string, b []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	return os.WriteFile(path, b, 0o644)
}

func Load(dir string) (*Corpus, error) {
	b, err := os.ReadFile(filepath.Join(dir, "corpus.json"))
	if err != nil {
		return nil, err
	}
	var c Corpus
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Corpus) Table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-18s %-6s %5s %5s %5s %5s %5s %4s %4s %6s %6s\n", "function", "diff", "cand", "gen", "comp", "kill", "surv", "eq", "dup", "score", "scoreNE")
	row := func(s Summary, name, diff string) {
		fmt.Fprintf(&b, "%-18s %-6s %5d %5d %5d %5d %5d %4d %4d %6.3f %6.3f\n", name, diff, s.Candidates, s.Generated, s.Compiling, s.Killed, s.Survived, s.Equivalent, s.Duplicates, s.Score, s.ScoreNonEquivalent)
	}
	for _, s := range c.Functions {
		row(s, s.Function, s.Difficulty)
	}
	row(c.Total, "TOTAL", "")
	return b.String()
}

func Rebuild(ctx context.Context, cfg Config, suite string, ids []string, out string) (*Corpus, *Plan, error) {
	tasks, err := LoadTasks(suite, ids)
	if err != nil {
		return nil, nil, err
	}
	p, err := MakePlan(cfg.Src, tasks, DefaultPerOp)
	if err != nil {
		return nil, nil, err
	}
	c, err := Build(ctx, cfg, p, DefaultPerOp)
	if err != nil {
		return nil, nil, err
	}
	if err := Write(out, c, p); err != nil {
		return nil, nil, err
	}
	return c, p, nil
}
