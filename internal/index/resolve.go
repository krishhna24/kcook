package index

import (
	"sort"
	"strings"
)

func Resolve(symbols []Symbol, refs []Ref) (edges []Edge, unresolved []Ref) {
	return ResolveScoped(symbols, refs, nil)
}

func ResolveScoped(symbols []Symbol, refs []Ref, g *IncludeGraph) (edges []Edge, unresolved []Ref) {
	byName := make(map[string][]*Symbol, len(symbols))
	for i := range symbols {
		s := &symbols[i]
		byName[s.Name] = append(byName[s.Name], s)
	}
	for _, ss := range byName {
		sort.Slice(ss, func(i, j int) bool { return lessSym(ss[i], ss[j]) })
	}

	type ekey struct {
		from, to SymbolID
		kind     RefKind
	}
	seen := map[ekey]bool{}
	for _, r := range refs {
		if r.Local {
			unresolved = append(unresolved, r)
			continue
		}
		var tu *TU
		if g != nil {
			tu = g.TU(r.File)
			if tu == nil {
				tu = &TU{Visible: map[string]bool{r.File: true}}
			}
		}
		t := pick(byName[r.ToName], r, tu)
		if t == nil {
			unresolved = append(unresolved, r)
			continue
		}
		kind := r.Kind
		if t.Kind == KindMacro {
			kind = RefMacro
		}
		k := ekey{r.From, t.ID, kind}
		if seen[k] {
			continue
		}
		seen[k] = true
		edges = append(edges, Edge{From: r.From, To: t.ID, Kind: kind})
	}
	return edges, unresolved
}

const noLevel = 1 << 30

func pick(cands []*Symbol, r Ref, tu *TU) *Symbol {
	var best *Symbol
	bestLevel, bestPrefix := noLevel, -1
	declared := false
	if tu != nil {
		for _, s := range cands {
			if (s.Kind == KindProto || s.Kind == KindGlobal && s.Extern) && tu.Visible[s.File] {
				declared = true
				break
			}
		}
	}
	for _, s := range cands {
		var lv int
		if tu == nil {
			lv = unscopedLevel(s, r)
		} else {
			lv = scopedLevel(s, r, tu, declared)
		}
		if lv == noLevel {
			continue
		}
		prefix := 0
		if tu != nil {
			prefix = commonDirLen(r.File, s.File)
		}
		if lv < bestLevel || lv == bestLevel && prefix > bestPrefix {
			best, bestLevel, bestPrefix = s, lv, prefix
		}
	}
	return best
}

func isDef(s *Symbol) bool {
	return s.Kind == KindFunc || s.Kind == KindGlobal && !s.Extern
}

func isDecl(s *Symbol) bool {
	return s.Kind == KindProto || s.Kind == KindGlobal && s.Extern
}

func isType(s *Symbol) bool { return s.Kind == KindTypedef || s.Kind == KindStruct }

func unscopedLevel(s *Symbol, r Ref) int {
	if s.Static && s.File != r.File {
		return noLevel
	}
	if r.Kind == RefType {
		if isType(s) {
			return 1
		}
		return noLevel
	}
	switch {
	case isDef(s) && s.Static:
		return 1
	case isDef(s):
		return 2
	case s.Kind == KindMacro:
		return 3
	case isDecl(s):
		return 4
	}
	return noLevel
}

func scopedLevel(s *Symbol, r Ref, tu *TU, declared bool) int {
	same, visible := s.File == r.File, tu.Visible[s.File]
	if r.Kind == RefType {
		switch {
		case !isType(s):
			return noLevel
		case same:
			return 1
		case visible:
			return 2
		case !tu.Complete && isHeader(s.File):
			return 3
		}
		return noLevel
	}
	if s.Static && !visible {
		return noLevel
	}
	switch {
	case isDef(s) && s.Static && same:
		return 1
	case isDef(s) && s.Static:
		return 2
	case isDef(s) && visible:
		return 3
	case isDef(s) && declared:
		return 4
	case s.Kind == KindFunc:
		return 5
	case s.Kind == KindMacro && visible:
		return 6
	case s.Kind == KindMacro && !tu.Complete && isHeader(s.File):
		return 7
	case isDecl(s) && visible:
		return 8
	case isDecl(s) && !tu.Complete && isHeader(s.File):
		return 9
	}
	return noLevel
}

func isHeader(file string) bool { return strings.HasSuffix(file, ".h") }

func lessSym(a, b *Symbol) bool {
	if a.File != b.File {
		return a.File < b.File
	}
	if a.StartLine != b.StartLine {
		return a.StartLine < b.StartLine
	}
	return a.ID < b.ID
}
