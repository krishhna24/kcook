package characterize

import (
	"reflect"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

func TestRankDefault(t *testing.T) {
	cases := []struct {
		usedBy []string
		dist   int
		want   float64
	}{
		{[]string{"a", "b", "c", "d"}, 1, 4},
		{[]string{"a", "b", "c"}, 2, 1.5},
		{[]string{"a"}, 2, 0.5},
		{[]string{"a", "b"}, 0, 2},
	}
	for _, c := range cases {
		if got := (DefaultRanker{}).Score(ContextItem{UsedBy: c.usedBy, Dist: c.dist}); got != c.want {
			t.Errorf("Score(refs=%d, dist=%d) = %v, want %v (M2 task 2.5)", len(c.usedBy), c.dist, got, c.want)
		}
	}
}

func item(name, file string, dist, refs, tokens int) ContextItem {
	used := make([]string, refs)
	for i := range used {
		used[i] = string(rune('a' + i))
	}
	return ContextItem{Symbol: index.Symbol{Name: name, File: file, StartLine: 1}, Dist: dist, UsedBy: used, Tokens: tokens}
}

func names(its []ContextItem) []string {
	out := []string{}
	for _, it := range its {
		out = append(out, it.Symbol.Name)
	}
	return out
}

func TestBudgetOrderAndGreedy(t *testing.T) {
	in := []ContextItem{
		item("tiny", "a.c", 2, 1, 1),
		item("big", "a.c", 1, 3, 50),
		item("Beta", "a.c", 1, 2, 10),
		item("alpha", "a.c", 1, 2, 10),
		item("far", "a.c", 2, 4, 10),
		item("dup", "b.c", 1, 1, 5),
		item("dup", "a.c", 1, 1, 5),
	}
	orig := append([]ContextItem(nil), in...)

	kept, cut := ApplyBudget(in, nil, Budget{})
	wantOrder := []string{"big", "Beta", "alpha", "far", "dup", "dup", "tiny"}
	if !reflect.DeepEqual(names(kept), wantOrder) || len(cut) != 0 {
		t.Fatalf("unlimited: kept %v cut %v, want %v", names(kept), names(cut), wantOrder)
	}
	if kept[4].Symbol.File != "a.c" || kept[5].Symbol.File != "b.c" {
		t.Errorf("same name and score: File should break the tie")
	}
	if kept[0].Score != 3 || kept[6].Score != 0.5 {
		t.Errorf("Score not filled in: %v %v", kept[0].Score, kept[6].Score)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Error("ApplyBudget modified its input slice")
	}

	kept, cut = ApplyBudget(in, nil, Budget{MaxTokens: 25})
	if want := []string{"Beta", "alpha", "dup"}; !reflect.DeepEqual(names(kept), want) {
		t.Errorf("budget 25: kept %v, want %v", names(kept), want)
	}
	if want := []string{"big", "far", "dup", "tiny"}; !reflect.DeepEqual(names(cut), want) {
		t.Errorf("budget 25: cut %v, want %v", names(cut), want)
	}
	for _, it := range cut {
		if it.Score == 0 {
			t.Errorf("cut items are scored too: %s", it.Symbol.Name)
		}
	}
}

type byTokens struct{}

func (byTokens) Score(it ContextItem) float64 { return -float64(it.Tokens) }

func TestBudgetCustomRanker(t *testing.T) {
	in := []ContextItem{item("a", "x.c", 1, 9, 30), item("b", "x.c", 1, 1, 5), item("c", "x.c", 1, 1, 10)}
	kept, _ := ApplyBudget(in, byTokens{}, Budget{MaxTokens: 15})
	if want := []string{"b", "c"}; !reflect.DeepEqual(names(kept), want) {
		t.Errorf("custom ranker: kept %v, want %v", names(kept), want)
	}
}
