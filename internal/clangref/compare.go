package clangref

import (
	"fmt"
	"sort"

	"github.com/krishhna24/kcook/internal/index"
)

type SymRef struct {
	Name string
	File string
	Line int
}

type OtherEdge struct {
	From, To SymRef
	Kind     index.RefKind
	Line     int
}

func FromIndex(ix *index.Index) []OtherEdge {
	type rk struct {
		from index.SymbolID
		name string
		kind index.RefKind
	}
	lines := map[rk]int{}
	for _, r := range ix.Refs {
		k := rk{r.From, r.ToName, r.Kind}
		if l, ok := lines[k]; !ok || r.Line < l {
			lines[k] = r.Line
		}
	}
	out := make([]OtherEdge, 0, len(ix.Edges))
	for _, e := range ix.Edges {
		f, ok1 := ix.Symbol(e.From)
		t, ok2 := ix.Symbol(e.To)
		if !ok1 || !ok2 {
			continue
		}
		out = append(out, OtherEdge{
			From: SymRef{f.Name, f.File, f.StartLine},
			To:   SymRef{t.Name, t.File, t.StartLine},
			Kind: e.Kind,
			Line: lines[rk{e.From, t.Name, e.Kind}],
		})
	}
	return out
}

type PR struct {
	Ref       int
	Found     int
	Other     int
	Correct   int
	Inactive  int
	Recall    float64
	Precision float64
	Missed    []string
	Extra     []string
}

type PRReport struct {
	ByClass  map[Class]*PR
	ByKind   map[index.RefKind]*PR
	Scope    int
	Unmapped int
}

type CompareOptions struct {
	Samples      int
	KeepExternal bool
}

func ComparePR(other []OtherEdge, ref *Graph, opt CompareOptions) PRReport {
	if opt.Samples == 0 {
		opt.Samples = 20
	}
	if ref.byName == nil {
		ref.index()
	}
	rep := PRReport{ByClass: map[Class]*PR{}, ByKind: map[index.RefKind]*PR{}}
	for _, c := range AllClasses {
		rep.ByClass[c] = &PR{}
	}
	for _, k := range []index.RefKind{index.RefCall, index.RefIdent, index.RefType, index.RefMacro} {
		rep.ByKind[k] = &PR{}
	}

	type key struct {
		from, to int
		kind     index.RefKind
	}
	scope := map[int]bool{}
	otherSet := map[key]bool{}
	type pending struct {
		e        OtherEdge
		from, to int
	}
	var inScope []pending
	for _, e := range other {
		from := ref.find(e.From, false)
		if from < 0 {
			if ref.inactive(e.From.File, e.From.Line) {
				rep.ByKind[e.Kind].Inactive++
			} else {
				rep.Unmapped++
			}
			continue
		}
		scope[from] = true
		inScope = append(inScope, pending{e, from, ref.find(e.To, true)})
	}
	rep.Scope = len(scope)

	refSet := map[key]bool{}
	for _, e := range ref.Edges {
		if !scope[e.From] {
			continue
		}
		refSet[key{e.From, e.To, e.Class.Kind()}] = true
	}
	for _, p := range inScope {
		pr := rep.ByKind[p.e.Kind]
		if pr == nil {
			continue
		}
		if ref.inactive(p.e.From.File, p.e.Line) || p.to < 0 && ref.inactive(p.e.To.File, p.e.To.Line) {
			pr.Inactive++
			continue
		}
		k := key{p.from, p.to, p.e.Kind}
		if p.to >= 0 && otherSet[k] {
			continue
		}
		pr.Other++
		if p.to >= 0 && refSet[k] {
			pr.Correct++
			otherSet[k] = true
		} else if len(pr.Extra) < opt.Samples {
			pr.Extra = append(pr.Extra, fmt.Sprintf("%s -> %s", p.e.From.Name, p.e.To.Name))
		}
		if p.to >= 0 {
			otherSet[k] = true
		}
	}
	counted := map[key]bool{}
	for _, e := range ref.Edges {
		if !scope[e.From] {
			continue
		}
		t := ref.Symbols[e.To]
		if !opt.KeepExternal && (!t.Defined || !t.InTree()) {
			continue
		}
		k := key{e.From, e.To, e.Class.Kind()}
		hit := otherSet[k]
		c := rep.ByClass[e.Class]
		c.Ref++
		if hit {
			c.Found++
		} else if len(c.Missed) < opt.Samples {
			c.Missed = append(c.Missed, fmt.Sprintf("%s -> %s (%s:%d)", ref.Symbols[e.From].Name, t.Name, ref.Symbols[e.From].File, e.Line))
		}
		if !counted[k] {
			counted[k] = true
			pk := rep.ByKind[e.Class.Kind()]
			pk.Ref++
			if hit {
				pk.Found++
			} else if len(pk.Missed) < opt.Samples {
				pk.Missed = append(pk.Missed, fmt.Sprintf("%s -> %s", ref.Symbols[e.From].Name, t.Name))
			}
		}
	}
	for _, pr := range rep.ByClass {
		pr.finish()
	}
	for _, pr := range rep.ByKind {
		pr.finish()
	}
	return rep
}

func (p *PR) finish() {
	p.Recall, p.Precision = 1, 1
	if p.Ref > 0 {
		p.Recall = float64(p.Found) / float64(p.Ref)
	}
	if p.Other > 0 {
		p.Precision = float64(p.Correct) / float64(p.Other)
	}
	sort.Strings(p.Missed)
	sort.Strings(p.Extra)
}

func (g *Graph) inactive(file string, line int) bool {
	if line <= 0 {
		return false
	}
	in, _ := g.IsInactive(file, line)
	return in
}

func (g *Graph) find(r SymRef, anyKind bool) int {
	best, bestDist, bestDef := -1, 1<<30, false
	for _, i := range g.byName[r.Name] {
		s := g.Symbols[i]
		if s.File != r.File || !anyKind && !s.Defined {
			continue
		}
		d := 0
		if r.Line > 0 && (r.Line < s.StartLine || r.Line > s.EndLine) {
			d = max(s.Line-r.Line, r.Line-s.Line) + 1
		}
		if s.Defined && !bestDef || s.Defined == bestDef && d < bestDist {
			best, bestDist, bestDef = i, d, s.Defined
		}
	}
	return best
}
