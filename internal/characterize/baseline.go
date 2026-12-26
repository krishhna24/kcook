package characterize

import (
	"maps"
	"math"
	"regexp"
	"slices"

	"github.com/krishhna24/kcook/internal/index"
)

type GrepIndex struct {
	ix  *index.Index
	src Source
	df  map[string]int
	n   int
}

var reIdent = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func NewGrepIndex(ix *index.Index, src Source) *GrepIndex {
	g := &GrepIndex{ix: ix, src: src, df: map[string]int{}}
	for _, f := range ix.Files {
		if f.Lines < 1 {
			continue
		}
		text, err := src.Lines(f.Path, 1, f.Lines)
		if err != nil {
			continue
		}
		g.n++
		seen := map[string]bool{}
		for _, w := range reIdent.FindAllString(text, -1) {
			if !seen[w] {
				seen[w] = true
				g.df[w]++
			}
		}
	}
	return g
}

const bm25K1 = 1.2

func (g *GrepIndex) Context(req Request, related []RelatedFunction, budget Budget) (ContextBundle, error) {
	roots := map[index.SymbolID]bool{}
	for _, rf := range related {
		for _, id := range rf.Callbacks {
			roots[id] = true
		}
	}
	type cand struct {
		users map[string]bool
		file  string
	}
	cands := map[string]*cand{}
	var order []string
	for _, rf := range related {
		for _, id := range slices.Sorted(maps.Values(rf.Callbacks)) {
			sym, ok := g.ix.Symbol(id)
			if !ok {
				continue
			}
			body, err := SymbolText(g.src, sym)
			if err != nil {
				return ContextBundle{}, err
			}
			for _, w := range reIdent.FindAllString(stripComments(body), -1) {
				if cKeywords[w] || req.Masked(w) {
					continue
				}
				c := cands[w]
				if c == nil {
					c = &cand{users: map[string]bool{}, file: sym.File}
					cands[w] = c
					order = append(order, w)
				}
				c.users[rf.SQLName] = true
			}
		}
	}

	scores := map[index.SymbolID]float64{}
	var items []ContextItem
	seen := map[index.SymbolID]bool{}
	for _, w := range order {
		c := cands[w]
		sym, ok := visibleDecl(g.ix, w, c.file)
		if !ok || roots[sym.ID] || seen[sym.ID] {
			continue
		}
		seen[sym.ID] = true
		it, err := newItem(g.src, sym, false)
		if err != nil {
			return ContextBundle{}, err
		}
		it.Dist, it.UsedBy = 1, sortedSet(c.users)
		df := float64(g.df[w])
		idf := math.Log(1 + (float64(g.n)-df+0.5)/(df+0.5))
		tf := float64(len(c.users))
		scores[sym.ID] = idf * tf * (bm25K1 + 1) / (tf + bm25K1)
		items = append(items, it)
	}
	kept, cut := ApplyBudget(items, idScores(scores), budget)
	b := ContextBundle{Items: kept, Cut: cut, Budget: budget, Scoped: []ScopeNote{}}
	for _, it := range kept {
		b.Tokens += it.Tokens
	}
	return b, nil
}

type idScores map[index.SymbolID]float64

func (m idScores) Score(it ContextItem) float64 { return m[it.Symbol.ID] }
