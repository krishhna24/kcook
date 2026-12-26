package characterize

import (
	"errors"
	"slices"
	"sort"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

var macroCategory = map[string]Category{
	"FUNCTION": Scalar, "VFUNCTION": Scalar, "SFUNCTION": Scalar, "DFUNCTION": Scalar,
	"PURE_DATE": Scalar, "STR_FUNCTION": Scalar, "FUNCTION2": Scalar, "MFUNCTION": Scalar,
	"INTERNAL_FUNCTION": Scalar, "JFUNCTION": Scalar, "LIKEFUNC": Scalar,
	"INLINE_FUNC": Scalar, "TEST_FUNC": Scalar,
	"WAGGREGATE":    Aggregate,
	"WINDOWFUNCALL": Window, "WINDOWFUNCX": Window, "WINDOWFUNCNOOP": Window,
}

func CategoryOf(r engine.Registration) Category { return macroCategory[r.Macro] }

func FindRelated(req Request, regs []engine.Registration, ix *index.Index, opts RelatedOptions) ([]RelatedFunction, error) {
	if ix == nil {
		return nil, errors.New("nil index")
	}
	type groupKey struct{ file, primary string }
	type group struct {
		rep   engine.Registration
		score int
		why   []Reason
		names map[string]bool
		nargs map[int]bool
	}
	groups := map[groupKey]*group{}
	var order []groupKey

	for _, row := range regs {
		reasons, score, ok := relatedReasons(req, row)
		if !ok {
			continue
		}
		k := groupKey{row.File, row.Primary()}
		g := groups[k]
		if g == nil {
			g = &group{rep: row, score: score, why: reasons, names: map[string]bool{}, nargs: map[int]bool{}}
			groups[k] = g
			order = append(order, k)
		} else if score > g.score || (score == g.score && row.Line < g.rep.Line) {
			g.rep, g.score, g.why = row, score, reasons
		}
		g.names[row.SQLName] = true
		if row.NArgOK {
			g.nargs[row.NArg] = true
		}
	}

	out := make([]RelatedFunction, 0, len(order))
	for _, k := range order {
		g := groups[k]
		rf := RelatedFunction{
			SQLName:      g.rep.SQLName,
			Registration: g.rep,
			Category:     CategoryOf(g.rep),
			Reasons:      g.why,
			Score:        g.score,
			Callbacks:    map[string]index.SymbolID{},
		}
		for n := range g.names {
			if n != rf.SQLName {
				rf.Aliases = append(rf.Aliases, n)
			}
		}
		sort.Strings(rf.Aliases)
		for n := range g.nargs {
			rf.NArgs = append(rf.NArgs, n)
		}
		sort.Ints(rf.NArgs)
		for role, name := range g.rep.Callbacks {
			if id, ok := resolveCallback(ix, name, g.rep.File); ok {
				rf.Callbacks[role] = id
			} else {
				rf.Missing = append(rf.Missing, role)
			}
		}
		sort.Strings(rf.Missing)
		out = append(out, rf)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].SQLName < out[j].SQLName
	})
	limit := opts.MaxRelated
	if limit <= 0 {
		limit = DefaultMaxRelated
	}
	if opts.Diverse {
		return diversify(out, limit), nil
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func relatedReasons(req Request, row engine.Registration) (reasons []Reason, score int, ok bool) {
	if row.SQLName == req.Name || row.Primary() == "" || CategoryOf(row) != req.Category {
		return nil, 0, false
	}
	for _, cb := range row.Callbacks {
		if req.Masked(cb) {
			return nil, 0, false
		}
	}
	has := map[Reason]bool{
		ReasonSameMacro:    req.Hints.Macro != "" && row.Macro == req.Hints.Macro,
		ReasonSameTable:    req.Hints.Table != "" && row.Table == req.Hints.Table,
		ReasonSameCategory: true,
		ReasonSameNArg:     row.NArgOK && slices.Contains(req.NArgs, row.NArg),
	}
	for _, r := range reasonOrder {
		if has[r] {
			reasons = append(reasons, r)
			score += reasonWeight[r]
		}
	}
	if len(reasons) == 1 {
		return nil, 0, false
	}
	return reasons, score, true
}

func resolveCallback(ix *index.Index, name, file string) (index.SymbolID, bool) {
	var local, global *index.Symbol
	for _, s := range ix.Lookup(name) {
		if s.Kind != index.KindFunc {
			continue
		}
		c := s
		switch {
		case s.File == file:
			if local == nil || s.StartLine < local.StartLine {
				local = &c
			}
		case !s.Static:
			if global == nil || s.File < global.File || (s.File == global.File && s.StartLine < global.StartLine) {
				global = &c
			}
		}
	}
	if local != nil {
		return local.ID, true
	}
	if global != nil {
		return global.ID, true
	}
	return "", false
}
