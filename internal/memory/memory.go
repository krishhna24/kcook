package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/validate"
)

type Gate struct {
	MinLevel validate.Level
	Require  []validate.Stage
}

var DefaultGate = Gate{MinLevel: validate.L3, Require: []validate.Stage{validate.StageSQL}}

func (g Gate) String() string {
	var b strings.Builder
	b.WriteString(g.MinLevel.String())
	for _, s := range g.Require {
		b.WriteString("+" + string(s))
	}
	return b.String()
}

func (g Gate) Check(rep validate.Report) (bool, string) {
	if rep.Verdict != validate.VerdictPass {
		return false, fmt.Sprintf("verdict is %s, the gate needs pass", rep.Verdict)
	}
	required := map[validate.Stage]bool{}
	for _, s := range g.Require {
		required[s] = true
	}
	for _, s := range []validate.Stage{validate.StageSyntax, validate.StageCompliance, validate.StageBuild} {
		if s.Level() <= g.MinLevel {
			required[s] = true
		}
	}
	if g.MinLevel >= validate.L3 {
		required[validate.StageSQL] = true
	}
	for s := range required {
		st := rep.Stage(s)
		if st.Status != validate.StatusPass {
			why := st.Reason
			if st.Status == "" {
				why = "did not run"
			}
			return false, fmt.Sprintf("gate %s needs stage %s to pass, it is %s (%s)", g, s, cmp.Or(string(st.Status), "missing"), why)
		}
	}
	return true, ""
}

type Memory struct {
	Store *store.Store
	Gate  Gate
}

func New(s *store.Store, g Gate) *Memory { return &Memory{Store: s, Gate: g} }

type Solution struct {
	SQLName    string
	Category   string
	SigShape   string
	RefIDs     []string
	RefNames   []string
	ToolCalls  int
	Trajectory []string
	Code       string
	Diff       string
	Summary    string
	SessionID  string
}

func (s Solution) FunctionKey() string { return s.SQLName + "/" + s.SigShape }

func SigShape(nargs []int, argTypes []string, returns string) string {
	ns := make([]string, len(nargs))
	for i, n := range nargs {
		ns[i] = strconv.Itoa(n)
	}
	return strings.Join(ns, ",") + ":" + strings.Join(argTypes, ",") + "->" + returns
}

type Decision struct {
	Stored bool
	ID     int64
	Reason string
}

func (m *Memory) Offer(ctx context.Context, sol Solution, rep validate.Report) (Decision, error) {
	if ok, why := m.Gate.Check(rep); !ok {
		return Decision{Reason: "quality gate: " + why}, nil
	}
	if sol.SQLName == "" || sol.Category == "" || strings.TrimSpace(sol.Code) == "" {
		return Decision{}, errors.New("memory: solution needs a name, a category and code")
	}
	existing, err := m.Store.SolutionsByCategory(ctx, sol.Category)
	if err != nil {
		return Decision{}, err
	}
	counts := make([]int, len(existing))
	for i, e := range existing {
		counts[i] = e.ToolCalls
	}
	if changed, why := ChangesStats(counts, sol.ToolCalls); !changed {
		return Decision{Reason: "distribution rule: " + why}, nil
	}
	id, err := m.Store.InsertSolution(ctx, store.SolutionRecord{
		FunctionKey: sol.FunctionKey(), SQLName: sol.SQLName, Category: sol.Category, SigShape: sol.SigShape,
		RefIDs: sol.RefIDs, RefNames: sol.RefNames, ToolCalls: sol.ToolCalls, Trajectory: sol.Trajectory,
		Code: sol.Code, Diff: sol.Diff, Summary: sol.Summary, Gate: m.Gate.String(), SessionID: sol.SessionID,
	})
	if err != nil {
		return Decision{}, err
	}
	return Decision{Stored: true, ID: id, Reason: "passed gate " + m.Gate.String() + " and changed the category's tool-call statistics"}, nil
}

type Stats struct{ Min, Median, Max int }

func StatsOf(counts []int) (s Stats, ok bool) {
	if len(counts) == 0 {
		return Stats{}, false
	}
	c := slices.Sorted(slices.Values(counts))
	return Stats{Min: c[0], Median: c[(len(c)-1)/2], Max: c[len(c)-1]}, true
}

func ChangesStats(counts []int, n int) (bool, string) {
	before, ok := StatsOf(counts)
	if !ok {
		return true, "first entry of its category"
	}
	after, _ := StatsOf(append(slices.Clone(counts), n))
	if before != after {
		return true, fmt.Sprintf("stats %v -> %v", before, after)
	}
	return false, fmt.Sprintf("tool calls %d leave min/median/max %d/%d/%d unchanged", n, before.Min, before.Median, before.Max)
}

type Query struct {
	Category string
	SigShape string
	RefIDs   []string
	RefNames []string
	Exclude  string
	K        int
}

type Hit struct {
	store.SolutionRecord
	Score float64
	Why   string
}

func (m *Memory) Retrieve(ctx context.Context, q Query) ([]Hit, error) {
	k := q.K
	if k <= 0 {
		k = 3
	}
	all, err := m.Store.SolutionsByCategory(ctx, q.Category)
	if err != nil {
		return nil, err
	}
	var cands []Hit
	for _, r := range all {
		if q.Exclude != "" && r.SQLName == q.Exclude {
			continue
		}
		cands = append(cands, Hit{SolutionRecord: r, Score: similarity(q, r), Why: "similar"})
	}
	bySim := func(h []Hit) {
		slices.SortStableFunc(h, func(a, b Hit) int {
			return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ID, b.ID))
		})
	}
	if len(cands) <= k {
		bySim(cands)
		return cands, nil
	}
	counts := make([]int, len(cands))
	for i, c := range cands {
		counts[i] = c.ToolCalls
	}
	st, _ := StatsOf(counts)
	picked := map[int64]bool{}
	var out []Hit
	for _, target := range []struct {
		n   int
		why string
	}{{st.Min, "min"}, {st.Median, "median"}, {st.Max, "max"}} {
		best := -1
		for i, c := range cands {
			if c.ToolCalls != target.n || picked[c.ID] {
				continue
			}
			if best < 0 || c.Score > cands[best].Score {
				best = i
			}
		}
		if best >= 0 && len(out) < k {
			h := cands[best]
			h.Why = target.why
			out = append(out, h)
			picked[h.ID] = true
		}
	}
	rest := []Hit{}
	for _, c := range cands {
		if !picked[c.ID] {
			rest = append(rest, c)
		}
	}
	bySim(rest)
	for _, c := range rest {
		if len(out) >= k {
			break
		}
		out = append(out, c)
	}
	return out, nil
}

func similarity(q Query, r store.SolutionRecord) float64 {
	s := 0.0
	switch {
	case q.SigShape != "" && q.SigShape == r.SigShape:
		s += 2
	case q.SigShape != "" && arity(q.SigShape) == arity(r.SigShape):
		s++
	}
	if len(q.RefIDs) > 0 && len(r.RefIDs) > 0 {
		s += 2 * jaccard(q.RefIDs, r.RefIDs)
	} else {
		s += 2 * jaccard(q.RefNames, r.RefNames)
	}
	return s
}

func arity(shape string) string { a, _, _ := strings.Cut(shape, ":"); return a }

func jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	inter, union := 0, len(set)
	seen := map[string]bool{}
	for _, y := range b {
		if seen[y] {
			continue
		}
		seen[y] = true
		if set[y] {
			inter++
		} else {
			union++
		}
	}
	return float64(inter) / float64(union)
}

type Fix struct {
	Kind      validate.Kind
	Category  string
	SQLName   string
	Failure   string
	Change    string
	SessionID string
}

func (m *Memory) OfferFixes(ctx context.Context, fixes []Fix, final validate.Report) (int, string, error) {
	if len(fixes) == 0 {
		return 0, "no fixes", nil
	}
	if ok, why := m.Gate.Check(final); !ok {
		return 0, "quality gate: " + why, nil
	}
	n := 0
	for _, f := range fixes {
		if f.Kind == "" || strings.TrimSpace(f.Change) == "" {
			continue
		}
		if _, err := m.Store.InsertFix(ctx, store.FixRecord{
			Kind: string(f.Kind), Category: f.Category, SQLName: f.SQLName,
			Failure: f.Failure, Fix: f.Change, SessionID: f.SessionID,
		}); err != nil {
			return n, "", err
		}
		n++
	}
	return n, "final candidate passed gate " + m.Gate.String(), nil
}

func (m *Memory) Fixes(ctx context.Context, kind validate.Kind, category string, k int) ([]store.FixRecord, error) {
	if k <= 0 {
		k = 2
	}
	all, err := m.Store.FixesByKind(ctx, string(kind), 0)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Category == category && all[j].Category != category })
	if len(all) > k {
		all = all[:k]
	}
	return all, nil
}
