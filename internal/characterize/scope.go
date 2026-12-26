package characterize

import "github.com/krishhna24/kcook/internal/index"

func ScopeEdge(ix *index.Index, e index.Edge) (index.Edge, Verdict) {
	from, ok := ix.Symbol(e.From)
	if !ok {
		return e, Drop
	}
	to, ok := ix.Symbol(e.To)
	if !ok {
		return e, Drop
	}
	f := from.File

	if to.File == f || IsHeader(to.File) {
		return e, Keep
	}
	if !to.Static && (to.Kind == index.KindFunc || to.Kind == index.KindGlobal) {
		for _, s := range ix.Lookup(to.Name) {
			if IsHeader(s.File) && (s.Kind == index.KindProto || s.Kind == index.KindGlobal || s.Kind == index.KindMacro) {
				return e, Keep
			}
		}
	}
	var repl *index.Symbol
	for _, s := range ix.Lookup(to.Name) {
		if s.ID == to.ID || (s.File != f && !IsHeader(s.File)) {
			continue
		}
		if e.Kind == index.RefType && s.Kind != index.KindTypedef && s.Kind != index.KindStruct {
			continue
		}
		if repl == nil || betterRebind(s, *repl, f) {
			c := s
			repl = &c
		}
	}
	if repl == nil {
		return e, Drop
	}
	out := e
	out.To = repl.ID
	if repl.Kind == index.KindMacro {
		out.Kind = index.RefMacro
	}
	return out, Rebound
}

func betterRebind(a, b index.Symbol, f string) bool {
	if (a.File == f) != (b.File == f) {
		return a.File == f
	}
	if a.File != b.File {
		return a.File < b.File
	}
	return a.StartLine < b.StartLine
}
