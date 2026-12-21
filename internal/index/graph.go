package index

import "sort"

type Direction int

const (
	Out Direction = iota
	In
	Both
)

type Graph struct {
	out map[SymbolID][]Edge
	in  map[SymbolID][]Edge
}

type Subgraph struct {
	Root  SymbolID
	Dist  map[SymbolID]int
	Edges []Edge
}

func NewGraph(edges []Edge) *Graph {
	g := &Graph{out: map[SymbolID][]Edge{}, in: map[SymbolID][]Edge{}}
	seen := make(map[Edge]bool, len(edges))
	for _, e := range edges {
		if seen[e] {
			continue
		}
		seen[e] = true
		g.out[e.From] = append(g.out[e.From], e)
		g.in[e.To] = append(g.in[e.To], e)
	}
	for _, es := range g.out {
		sort.Slice(es, func(i, j int) bool {
			if es[i].To != es[j].To {
				return es[i].To < es[j].To
			}
			return es[i].Kind < es[j].Kind
		})
	}
	for _, es := range g.in {
		sort.Slice(es, func(i, j int) bool {
			if es[i].From != es[j].From {
				return es[i].From < es[j].From
			}
			return es[i].Kind < es[j].Kind
		})
	}
	return g
}

func (g *Graph) Out(id SymbolID) []Edge { return g.out[id] }

func (g *Graph) In(id SymbolID) []Edge { return g.in[id] }

func (g *Graph) Neighborhood(root SymbolID, hops int, dir Direction) Subgraph {
	sg := Subgraph{Root: root, Dist: map[SymbolID]int{root: 0}}
	if hops <= 0 {
		return sg
	}
	seenEdge := map[Edge]bool{}
	frontier := []SymbolID{root}
	for d := 0; d < hops && len(frontier) > 0; d++ {
		var next []SymbolID
		for _, u := range frontier {
			visit := func(e Edge, v SymbolID) {
				if !seenEdge[e] {
					seenEdge[e] = true
					sg.Edges = append(sg.Edges, e)
				}
				if _, ok := sg.Dist[v]; !ok {
					sg.Dist[v] = d + 1
					next = append(next, v)
				}
			}
			if dir == Out || dir == Both {
				for _, e := range g.out[u] {
					visit(e, e.To)
				}
			}
			if dir == In || dir == Both {
				for _, e := range g.in[u] {
					visit(e, e.From)
				}
			}
		}
		frontier = next
	}
	return sg
}
