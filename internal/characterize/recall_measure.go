package characterize

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/clangref"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

const recallGenerated = "go test ./internal/characterize -run TestSQLiteContextRecall (KCOOK_SQLITE_SRC set)"

type RecallInput struct {
	Index         *index.Index
	Registrations []engine.Registration
	Graph         *clangref.Graph
	Source        Source
	Suite         string
	Logf          func(format string, args ...any)
}

func MeasureRecall(in RecallInput) (*RecallResults, error) {
	logf := in.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	tasks, err := loadMaskedTasks(in.Suite)
	if err != nil {
		return nil, err
	}
	ix, src, regs := in.Index, in.Source, in.Registrations
	grep := NewGrepIndex(ix, src)
	budgets := []int{2000, 4000, 8000, 16000}
	res := &RecallResults{
		Generated: recallGenerated,
		Truth:     "clangref.GroundTruth, DepClasses, defined in the tree, mapped to index IDs", Budgets: budgets,
		Strategies: strategyNames(),
	}
	for _, mt := range tasks {
		req, ok := maskedRequest(mt, regs)
		if !ok {
			logf("%s: no registration row in the tree, skipped", mt.ID)
			continue
		}
		truth, inIndex := clangTruth(in.Graph, ix, mt, logf)
		tr := RecallTask{
			ID: mt.ID, SQLName: mt.SQLName, Difficulty: mt.Difficulty, Category: string(req.Category),
			Truth: len(truth), TruthInIndex: inIndex, ByStrategy: map[string][]RecallPoint{},
		}
		for _, st := range strategies() {
			for _, bud := range append([]int{0}, budgets...) {
				b, rel, err := st.run(ix, src, grep, req, regs, Budget{MaxTokens: bud})
				if err != nil {
					return nil, fmt.Errorf("%s/%s: %w", mt.ID, st.name, err)
				}
				for _, it := range b.Items {
					if req.Masked(it.Symbol.Name) {
						res.Leaks = append(res.Leaks, fmt.Sprintf("%s/%s: masked %s leaked into the context", mt.ID, st.name, it.Symbol.Name))
					}
				}
				r := ContextRecall(b, truth)
				tr.ByStrategy[st.name] = append(tr.ByStrategy[st.name], RecallPoint{
					Budget: bud, Recall: r.Recall,
					Precision: r.Precision, F1: r.F1, Hits: r.Hits, Context: r.Context, Tokens: b.Tokens, Related: rel,
				})
			}
		}
		res.Tasks = append(res.Tasks, tr)
	}
	if len(res.Tasks) == 0 {
		return nil, fmt.Errorf("%s: no tasks evaluated", in.Suite)
	}
	res.summarize()
	return res, nil
}

type strategy struct {
	name, desc string
	run        func(ix *index.Index, src Source, grep *GrepIndex, req Request, regs []engine.Registration, b Budget) (ContextBundle, int, error)
}

func graphStrategy(name, desc string, rel RelatedOptions, ctxOpts ContextOptions) strategy {
	return strategy{name, desc, func(ix *index.Index, src Source, _ *GrepIndex, req Request, regs []engine.Registration, b Budget) (ContextBundle, int, error) {
		related, err := FindRelated(req, regs, ix, rel)
		if err != nil {
			return ContextBundle{}, 0, err
		}
		o := ctxOpts
		o.Budget, o.MaxFanIn = b, 50
		bundle, err := BuildContext(ix, src, req, related, o)
		return bundle, len(related), err
	}}
}

func strategies() []strategy {
	view := ContextOptions{Ranker: ViewRanker{CostAware: true}, Predict: true}
	return []strategy{
		{
			"grep-bm25", "identifiers grepped from the related callbacks' text, BM25-ranked (no graph)",
			func(ix *index.Index, _ Source, grep *GrepIndex, req Request, regs []engine.Registration, b Budget) (ContextBundle, int, error) {
				related, err := FindRelated(req, regs, ix, RelatedOptions{})
				if err != nil {
					return ContextBundle{}, 0, err
				}
				bundle, err := grep.Context(req, related, b)
				return bundle, len(related), err
			},
		},
		graphStrategy("khop1", "fixed 1-hop neighborhood, closest first (DistanceRanker)", RelatedOptions{}, ContextOptions{Hops: 1, Ranker: DistanceRanker{}}),
		graphStrategy("khop2", "fixed 2-hop neighborhood, closest first (DistanceRanker)", RelatedOptions{}, ContextOptions{Hops: 2, Ranker: DistanceRanker{}}),
		graphStrategy("default", "2 hops, DefaultRanker = RefCount/Dist (the M2 spec)", RelatedOptions{}, ContextOptions{Hops: 2}),
		graphStrategy("default-cost", "DefaultRanker divided by sqrt(tokens/32) (cost term alone)", RelatedOptions{},
			ContextOptions{Ranker: costOnly{}}),
		graphStrategy("view", "2 hops, ViewRanker (CostAware) + predicted callees (CLI default)", RelatedOptions{}, view),
		graphStrategy("view-nocost", "view without the cost term", RelatedOptions{}, ContextOptions{Ranker: ViewRanker{}, Predict: true}),
		graphStrategy("view-nopredict", "view without the predicted-callee view", RelatedOptions{}, ContextOptions{Ranker: ViewRanker{CostAware: true}}),
		graphStrategy("view+diverse", "view with diverse siblings (RelatedOptions.Diverse)", RelatedOptions{Diverse: true}, view),
	}
}

type costOnly struct{}

func (costOnly) Score(it ContextItem) float64 {
	s := DefaultRanker{}.Score(it)
	if it.Tokens > 32 {
		s /= math.Sqrt(float64(it.Tokens) / 32)
	}
	return s
}

func strategyNames() map[string]string {
	m := map[string]string{}
	for _, s := range strategies() {
		m[s.name] = s.desc
	}
	return m
}

type maskedTask struct {
	ID         string `json:"id"`
	SQLName    string `json:"sql_name"`
	Difficulty string `json:"difficulty"`
	Mask       struct {
		File          string   `json:"file"`
		Callbacks     []string `json:"callbacks"`
		Registrations []string `json:"registrations"`
	} `json:"mask"`
	Tests []struct {
		SQL    string   `json:"sql"`
		Expect []string `json:"expect"`
	} `json:"tests"`
}

func loadMaskedTasks(path string) ([]maskedTask, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var suite struct {
		Tasks []maskedTask `json:"tasks"`
	}
	if err := json.Unmarshal(data, &suite); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return suite.Tasks, nil
}

func maskedRequest(mt maskedTask, regs []engine.Registration) (Request, bool) {
	masked := map[string]bool{}
	for _, cb := range mt.Mask.Callbacks {
		masked[cb] = true
	}
	var rows []engine.Registration
	for _, r := range regs {
		if r.File == mt.Mask.File && masked[r.Primary()] {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		return Request{}, false
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Line < rows[j].Line })
	rep := rows[0]
	for _, r := range rows {
		if r.SQLName == mt.SQLName && CategoryOf(r) == Aggregate {
			rep = r
			break
		}
	}
	nargs := map[int]bool{}
	for _, r := range rows {
		if r.SQLName == rep.SQLName && r.NArgOK && CategoryOf(r) == CategoryOf(rep) {
			nargs[r.NArg] = true
		}
	}
	req := Request{
		Name: mt.SQLName, Engine: "sqlite", Category: CategoryOf(rep),
		Hints: Hints{Macro: rep.Macro, Table: rep.Table}, Mask: append([]string(nil), mt.Mask.Callbacks...),
	}
	for n := range nargs {
		req.NArgs = append(req.NArgs, n)
	}
	sort.Ints(req.NArgs)
	sort.Strings(req.Mask)
	for _, tc := range mt.Tests {
		ex := Example{SQL: tc.SQL}
		if len(tc.Expect) > 0 {
			ex.Expected = tc.Expect[0]
			ex.Null = tc.Expect[0] == "NULL"
		}
		req.Examples = append(req.Examples, ex)
	}
	return req, true
}

func clangTruth(g *clangref.Graph, ix *index.Index, mt maskedTask, logf func(string, ...any)) ([]index.SymbolID, int) {
	self := map[string]bool{}
	for _, cb := range mt.Mask.Callbacks {
		self[cb] = true
	}
	seen := map[index.SymbolID]bool{}
	var out []index.SymbolID
	for _, cb := range mt.Mask.Callbacks {
		deps, err := g.GroundTruth(cb, clangref.TruthOptions{File: mt.Mask.File, Classes: clangref.DepClasses})
		if err != nil {
			logf("%s: %v", mt.ID, err)
			continue
		}
		for _, d := range deps {
			if self[d.Name] || d.ID == "" || seen[d.ID] || !d.InTree() {
				continue
			}
			seen[d.ID] = true
			out = append(out, d.ID)
		}
	}
	slices.Sort(out)
	n := 0
	for _, id := range out {
		if _, ok := ix.Symbol(id); ok {
			n++
		}
	}
	return out, n
}

type RecallPoint struct {
	Budget    int     `json:"budget"`
	Recall    float64 `json:"recall"`
	Precision float64 `json:"precision"`
	F1        float64 `json:"f1"`
	Hits      int     `json:"hits"`
	Context   int     `json:"context"`
	Tokens    int     `json:"tokens"`
	Related   int     `json:"related"`
}

type RecallTask struct {
	ID           string                   `json:"id"`
	SQLName      string                   `json:"sql_name"`
	Difficulty   string                   `json:"difficulty"`
	Category     string                   `json:"category"`
	Truth        int                      `json:"truth"`
	TruthInIndex int                      `json:"truth_in_index"`
	ByStrategy   map[string][]RecallPoint `json:"by_strategy"`
}

type RecallSummary struct {
	Strategy      string    `json:"strategy"`
	MeanRecall    []float64 `json:"mean_recall"`
	MeanPrecision []float64 `json:"mean_precision"`
	MeanF1        []float64 `json:"mean_f1"`
	MeanTokens    []float64 `json:"mean_tokens"`
	Wins          int       `json:"wins_at_8k"`
}

type RecallResults struct {
	Generated  string            `json:"generated"`
	Truth      string            `json:"truth"`
	Budgets    []int             `json:"budgets"`
	Strategies map[string]string `json:"strategies"`
	Summary    []RecallSummary   `json:"summary"`
	Tasks      []RecallTask      `json:"tasks"`
	Leaks      []string          `json:"-"`
}

func (r *RecallResults) summarize() {
	n := float64(len(r.Tasks))
	best8k := map[string]float64{}
	for _, tr := range r.Tasks {
		for _, pts := range tr.ByStrategy {
			best8k[tr.ID] = max(best8k[tr.ID], pts[3].Recall)
		}
	}
	for _, st := range strategies() {
		s := RecallSummary{Strategy: st.name}
		for i := range len(r.Budgets) + 1 {
			var rec, prec, f1, tok float64
			for _, tr := range r.Tasks {
				p := tr.ByStrategy[st.name][i]
				rec, prec, f1, tok = rec+p.Recall, prec+p.Precision, f1+p.F1, tok+float64(p.Tokens)
			}
			s.MeanRecall = append(s.MeanRecall, round3(rec/n))
			s.MeanPrecision = append(s.MeanPrecision, round3(prec/n))
			s.MeanF1 = append(s.MeanF1, round3(f1/n))
			s.MeanTokens = append(s.MeanTokens, float64(int(tok/n)))
		}
		for _, tr := range r.Tasks {
			if tr.ByStrategy[st.name][3].Recall >= best8k[tr.ID]-1e-9 {
				s.Wins++
			}
		}
		r.Summary = append(r.Summary, s)
	}
}

func round3(x float64) float64 { return float64(int(x*1000+0.5)) / 1000 }

func (r *RecallResults) WriteFiles(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	js, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "recall.json"), append(js, '\n'), 0o644); err != nil {
		return err
	}

	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	p("# Context recall@budget on masked SQLite built-ins\n\n")
	p("Generated by `%s`; do not edit by hand. Raw numbers: `recall.json`.\n\n", r.Generated)
	p("- Tasks: %d masked built-ins from `testdata/bench/masked.json` (SQLite 3.55.0).\n", len(r.Tasks))
	p("- Ground truth: %s. Each task's truth is the union over its masked callbacks.\n", r.Truth)
	p("- Context: kept items only (`ContextBundle.Items`); tokens = `EstimateTokens` (bytes/4). Means are macro-averages over tasks.\n")
	p("- Every graph strategy uses `FindRelated` (8 siblings) and `MaxFanIn` 50.\n\n")
	p("| Strategy | What it is |\n|---|---|\n")
	for _, st := range strategies() {
		p("| `%s` | %s |\n", st.name, st.desc)
	}
	header := func(title string) {
		p("\n## %s\n\n| Strategy | unlimited | 2k | 4k | 8k | 16k |\n|---|---|---|---|---|---|\n", title)
	}
	row := func(name string, xs []float64, f string) {
		p("| `%s` |", name)
		for _, x := range xs {
			p(" "+f+" |", x)
		}
		p("\n")
	}
	header("Mean recall")
	for _, s := range r.Summary {
		row(s.Strategy, s.MeanRecall, "%.3f")
	}
	header("Mean precision")
	for _, s := range r.Summary {
		row(s.Strategy, s.MeanPrecision, "%.3f")
	}
	header("Mean F1")
	for _, s := range r.Summary {
		row(s.Strategy, s.MeanF1, "%.3f")
	}
	header("Mean tokens kept")
	for _, s := range r.Summary {
		row(s.Strategy, s.MeanTokens, "%.0f")
	}
	p("\n## Best-recall count at 8k (ties count for every strategy)\n\n| Strategy | tasks |\n|---|---|\n")
	for _, s := range r.Summary {
		p("| `%s` | %d / %d |\n", s.Strategy, s.Wins, len(r.Tasks))
	}
	p("\n## Per task: recall at 8k tokens\n\n`truth` = |ground truth|; `in index` = how many of them the tree-sitter index has a symbol for (the ceiling).\n\n")
	p("| Task | Difficulty | Category | truth | in index |")
	for _, st := range strategies() {
		p(" `%s` |", st.name)
	}
	p("\n|---|---|---|---|---|")
	for range strategies() {
		p("---|")
	}
	p("\n")
	for _, tr := range r.Tasks {
		p("| %s | %s | %s | %d | %d |", tr.SQLName, tr.Difficulty, tr.Category, tr.Truth, tr.TruthInIndex)
		for _, st := range strategies() {
			p(" %.2f |", tr.ByStrategy[st.name][3].Recall)
		}
		p("\n")
	}
	return os.WriteFile(filepath.Join(dir, "recall.md"), []byte(b.String()), 0o644)
}
