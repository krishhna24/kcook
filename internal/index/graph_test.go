package index

import "testing"

func TestNeighborhoodShortestDistance(t *testing.T) {
	g := NewGraph([]Edge{
		{From: "a", To: "b", Kind: RefCall},
		{From: "b", To: "c", Kind: RefCall},
		{From: "c", To: "d", Kind: RefCall},
		{From: "a", To: "d", Kind: RefCall},
		{From: "d", To: "a", Kind: RefCall},
	})
	sg := g.Neighborhood("a", 2, Out)
	want := map[SymbolID]int{"a": 0, "b": 1, "d": 1, "c": 2}
	if len(sg.Dist) != len(want) {
		t.Fatalf("Dist = %v, want %v", sg.Dist, want)
	}
	for k, v := range want {
		if sg.Dist[k] != v {
			t.Errorf("Dist[%s] = %d, want %d", k, sg.Dist[k], v)
		}
	}
	if got := g.Neighborhood("a", 0, Out); len(got.Dist) != 1 || len(got.Edges) != 0 {
		t.Errorf("hops=0 should return only the root, got %+v", got)
	}
	if in := g.Neighborhood("d", 1, In); in.Dist["a"] != 1 || in.Dist["c"] != 1 || len(in.Dist) != 3 {
		t.Errorf("In-neighborhood of d = %v", in.Dist)
	}
	if len(g.Out("a")) != 2 || g.Out("a")[0].To != "b" || g.Out("a")[1].To != "d" {
		t.Errorf("Out(a) should be [b d] sorted by neighbor id, got %+v", g.Out("a"))
	}
}

func TestNeighborhoodFixture(t *testing.T) {
	syms, refs := extractFixture(t)
	edges, _ := Resolve(syms, refs)
	g := NewGraph(edges)
	hash, _ := findSymbol(syms, "src/func.c", "hashFunc", KindFunc)
	strHash, _ := findSymbol(syms, "src/util.c", "strHash", KindFunc)
	utilHelper, _ := findSymbol(syms, "src/util.c", "helper", KindFunc)
	length, _ := findSymbol(syms, "src/func.c", "lengthFunc", KindFunc)
	reg, _ := findSymbol(syms, "src/func.c", "minidbRegisterBuiltinFunctions", KindFunc)

	two := g.Neighborhood(hash.ID, 2, Out)
	if two.Dist[strHash.ID] != 1 {
		t.Errorf("strHash should be 1 hop from hashFunc")
	}
	if d, ok := two.Dist[utilHelper.ID]; !ok || d != 2 {
		t.Errorf("util.c helper should be 2 hops from hashFunc (via strHash), got %d, %v", d, ok)
	}
	if _, ok := g.Neighborhood(hash.ID, 1, Out).Dist[utilHelper.ID]; ok {
		t.Errorf("util.c helper must not be within 1 hop")
	}
	if g.Neighborhood(length.ID, 1, In).Dist[reg.ID] != 1 {
		t.Errorf("the registration function should be an In-neighbor of lengthFunc")
	}
}
