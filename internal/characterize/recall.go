package characterize

import (
	"slices"
	"sort"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

func ContextRecall(bundle ContextBundle, truth []index.SymbolID) Recall {
	t := toSet(truth)
	c := toSet(bundle.IDs())
	r := Recall{Truth: len(t), Context: len(c), Missed: []index.SymbolID{}, Extra: []index.SymbolID{}}
	for id := range t {
		if c[id] {
			r.Hits++
		} else {
			r.Missed = append(r.Missed, id)
		}
	}
	for id := range c {
		if !t[id] {
			r.Extra = append(r.Extra, id)
		}
	}
	slices.Sort(r.Missed)
	slices.Sort(r.Extra)
	r.Recall, r.Precision = 1, 1
	if r.Truth > 0 {
		r.Recall = float64(r.Hits) / float64(r.Truth)
	}
	if r.Context > 0 {
		r.Precision = float64(r.Hits) / float64(r.Context)
	}
	if r.Recall+r.Precision > 0 {
		r.F1 = 2 * r.Recall * r.Precision / (r.Recall + r.Precision)
	}
	return r
}

func MaskedSymbols(ix *index.Index, regs []engine.Registration, req Request) []index.Symbol {
	var out []index.Symbol
	for _, name := range req.Mask {
		files := map[string]bool{}
		for _, r := range regs {
			for _, cb := range r.Callbacks {
				if cb == name {
					files[r.File] = true
				}
			}
		}
		for _, s := range ix.Lookup(name) {
			if s.Kind == index.KindFunc && (len(files) == 0 || files[s.File]) {
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].StartLine < out[j].StartLine
	})
	return out
}

type ScopeFunc func(index.Edge) (index.Edge, Verdict)

func GroundTruth(ix *index.Index, masked []index.Symbol, scope ScopeFunc) ([]index.SymbolID, error) {
	self := map[index.SymbolID]bool{}
	for _, s := range masked {
		self[s.ID] = true
	}
	seen := map[index.SymbolID]bool{}
	var out []index.SymbolID
	for _, e := range ix.Edges {
		if !self[e.From] {
			continue
		}
		if scope != nil {
			var v Verdict
			e, v = scope(e)
			switch v {
			case "":
				return nil, ErrNotImplemented
			case Drop:
				continue
			}
		}
		if self[e.To] || seen[e.To] {
			continue
		}
		seen[e.To] = true
		out = append(out, e.To)
	}
	slices.Sort(out)
	return out, nil
}

func toSet(ids []index.SymbolID) map[index.SymbolID]bool {
	m := make(map[index.SymbolID]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}
