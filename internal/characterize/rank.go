package characterize

import (
	"slices"
	"sort"
)

type DefaultRanker struct{}

func (DefaultRanker) Score(it ContextItem) float64 {
	return float64(it.RefCount()) / float64(max(it.Dist, 1))
}

func ApplyBudget(items []ContextItem, r Ranker, b Budget) (kept, cut []ContextItem) {
	if r == nil {
		r = DefaultRanker{}
	}
	ranked := slices.Clone(items)
	for i := range ranked {
		ranked[i].Score = r.Score(ranked[i])
	}
	sort.SliceStable(ranked, func(i, j int) bool { return rankLess(ranked[i], ranked[j]) })

	kept, cut = []ContextItem{}, []ContextItem{}
	total := 0
	for _, it := range ranked {
		if b.MaxTokens <= 0 || total+it.Tokens <= b.MaxTokens {
			kept = append(kept, it)
			total += it.Tokens
		} else {
			cut = append(cut, it)
		}
	}
	return kept, cut
}

func rankLess(a, b ContextItem) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.Dist != b.Dist {
		return a.Dist < b.Dist
	}
	if a.Symbol.Name != b.Symbol.Name {
		return a.Symbol.Name < b.Symbol.Name
	}
	if a.Symbol.File != b.Symbol.File {
		return a.Symbol.File < b.Symbol.File
	}
	return a.Symbol.StartLine < b.Symbol.StartLine
}
