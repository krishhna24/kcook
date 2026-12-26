package characterize

import (
	"sort"

	"github.com/krishhna24/kcook/internal/index"
)

func RankTargetFiles(related []RelatedFunction) []TargetFile {
	byFile := map[string]*TargetFile{}
	tables := map[string]map[string]bool{}
	for _, rf := range related {
		f := rf.Registration.File
		t := byFile[f]
		if t == nil {
			t = &TargetFile{Path: f}
			byFile[f] = t
			tables[f] = map[string]bool{}
		}
		t.Score += rf.Score
		tables[f][rf.Registration.Table] = true
	}
	out := make([]TargetFile, 0, len(byFile))
	for f, t := range byFile {
		t.Tables = sortedSet(tables[f])
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func TargetGuards(ix *index.Index, req Request, related []RelatedFunction, file string) Guards {
	var regStacks, cbStacks [][]string
	for _, rf := range related {
		r := rf.Registration
		if r.File != file || (req.Hints.Table != "" && r.Table != req.Hints.Table) {
			continue
		}
		regStacks = append(regStacks, r.Guards)
		if id, ok := rf.primaryCallback(); ok {
			if s, found := ix.Symbol(id); found {
				cbStacks = append(cbStacks, s.Guards)
			}
		}
	}
	return Guards{Registration: commonPrefix(regStacks), Callback: commonPrefix(cbStacks)}
}

func commonPrefix(stacks [][]string) []string {
	if len(stacks) == 0 {
		return []string{}
	}
	n := len(stacks[0])
	for _, st := range stacks[1:] {
		n = min(n, len(st))
		for i := range n {
			if st[i] != stacks[0][i] {
				n = i
				break
			}
		}
	}
	return append([]string{}, stacks[0][:n]...)
}
