package characterize

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/krishhna24/kcook/internal/index"
)

func BuildContext(ix *index.Index, src Source, req Request, related []RelatedFunction, opts ContextOptions) (ContextBundle, error) {
	if ix == nil || src == nil {
		return ContextBundle{}, errors.New("nil index or source")
	}
	hops := opts.Hops
	if hops <= 0 {
		hops = DefaultHops
	}

	roots := map[index.SymbolID]bool{}
	for _, rf := range related {
		for _, id := range rf.Callbacks {
			roots[id] = true
		}
	}
	g := newOutGraph(ix)

	type hit struct {
		dist   int
		usedBy map[string]bool
	}
	hits := map[index.SymbolID]*hit{}
	notes := map[ScopeNote]bool{}

	for _, rf := range related {
		dist := map[index.SymbolID]int{}
		var queue []index.SymbolID
		for _, id := range slices.Sorted(maps.Values(rf.Callbacks)) {
			if _, seen := dist[id]; !seen {
				dist[id] = 0
				queue = append(queue, id)
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			d := dist[cur]
			if d >= hops {
				continue
			}
			for _, e := range g.out[cur] {
				e2, v := ScopeEdge(ix, e)
				if v != Keep {
					notes[scopeNote(ix, e, e2, v)] = true
				}
				if v == Drop {
					continue
				}
				to := e2.To
				if roots[to] {
					continue
				}
				sym, ok := ix.Symbol(to)
				if !ok || req.Masked(sym.Name) {
					continue
				}
				if _, seen := dist[to]; seen {
					continue
				}
				dist[to] = d + 1
				if opts.MaxFanIn == 0 || g.fanIn(to) <= opts.MaxFanIn {
					queue = append(queue, to)
				}
			}
		}
		for id, d := range dist {
			if d == 0 {
				continue
			}
			h := hits[id]
			if h == nil {
				h = &hit{dist: d, usedBy: map[string]bool{}}
				hits[id] = h
			}
			h.dist = min(h.dist, d)
			h.usedBy[rf.SQLName] = true
		}
	}

	bodies := map[string]bool{}
	for _, n := range opts.Bodies {
		bodies[n] = true
	}
	items := make([]ContextItem, 0, len(hits))
	for _, id := range slices.Sorted(maps.Keys(hits)) {
		sym, _ := ix.Symbol(id)
		it, err := newItem(src, sym, bodies[sym.Name])
		if err != nil {
			return ContextBundle{}, err
		}
		it.Dist = hits[id].dist
		it.UsedBy = sortedSet(hits[id].usedBy)
		items = append(items, it)
	}
	if opts.Predict {
		var err error
		if items, err = addPredicted(ix, src, req, related, items, bodies); err != nil {
			return ContextBundle{}, err
		}
	}

	ranker := opts.Ranker
	if p, ok := ranker.(Preparer); ok {
		ranker = p.Prepare(req, related)
	}
	kept, cut := ApplyBudget(items, ranker, opts.Budget)
	b := ContextBundle{Items: kept, Cut: cut, Budget: opts.Budget, Scoped: []ScopeNote{}}
	for _, it := range kept {
		b.Tokens += it.Tokens
	}

	for n := range notes {
		b.Scoped = append(b.Scoped, n)
	}
	sort.Slice(b.Scoped, func(i, j int) bool {
		x, y := b.Scoped[i], b.Scoped[j]
		if x.FromFile != y.FromFile {
			return x.FromFile < y.FromFile
		}
		if x.FromName != y.FromName {
			return x.FromName < y.FromName
		}
		if x.ToName != y.ToName {
			return x.ToName < y.ToName
		}
		return x.ToFile < y.ToFile
	})
	return b, nil
}

func newItem(src Source, sym index.Symbol, withBody bool) (ContextItem, error) {
	it := ContextItem{Symbol: sym}
	if sym.Kind == index.KindFunc {
		it.Decl = sym.Signature + ";"
		if withBody {
			text, err := SymbolText(src, sym)
			if err != nil {
				return it, fmt.Errorf("body of %s: %w", sym.Name, err)
			}
			it.Body = text
		}
	} else {
		text, err := SymbolText(src, sym)
		if err != nil {
			return it, fmt.Errorf("declaration of %s: %w", sym.Name, err)
		}
		it.Decl = text
	}
	it.Tokens = EstimateTokens(it.Decl) + EstimateTokens(it.Body)
	return it, nil
}

func scopeNote(ix *index.Index, orig, now index.Edge, v Verdict) ScopeNote {
	from, _ := ix.Symbol(orig.From)
	to, _ := ix.Symbol(orig.To)
	n := ScopeNote{FromName: from.Name, FromFile: from.File, ToName: to.Name, ToFile: to.File, Verdict: v}
	if v == Rebound {
		if s, ok := ix.Symbol(now.To); ok {
			n.NewFile = s.File
		}
	}
	return n
}

type outGraph struct {
	out map[index.SymbolID][]index.Edge
	in  map[index.SymbolID]map[index.SymbolID]bool
}

func newOutGraph(ix *index.Index) *outGraph {
	g := &outGraph{out: map[index.SymbolID][]index.Edge{}, in: map[index.SymbolID]map[index.SymbolID]bool{}}
	for _, e := range ix.Edges {
		g.out[e.From] = append(g.out[e.From], e)
		if g.in[e.To] == nil {
			g.in[e.To] = map[index.SymbolID]bool{}
		}
		g.in[e.To][e.From] = true
	}
	for _, es := range g.out {
		sort.Slice(es, func(i, j int) bool {
			if es[i].To != es[j].To {
				return es[i].To < es[j].To
			}
			return es[i].Kind < es[j].Kind
		})
	}
	return g
}

func (g *outGraph) fanIn(id index.SymbolID) int { return len(g.in[id]) }

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
