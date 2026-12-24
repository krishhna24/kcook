package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)

	a := index.Symbol{
		ID: index.NewSymbolID("f.c", index.KindFunc, "a", 12), Name: "a", NameOffset: 12, Kind: index.KindFunc,
		File: "f.c", StartLine: 1, EndLine: 3, Static: true, Signature: "static void a(void)", Guards: []string{"X"},
	}
	b := index.Symbol{
		ID: index.NewSymbolID("f.c", index.KindFunc, "b", 40), Name: "b", NameOffset: 40, Kind: index.KindFunc,
		File: "f.c", StartLine: 5, EndLine: 7, Signature: "void b(void)",
	}
	edges := []index.Edge{{From: b.ID, To: a.ID, Kind: index.RefCall}}
	ix := index.NewFromParts("/repo", []index.File{{Path: "f.c", Lang: index.LangC, Hash: "h", Bytes: 10, Lines: 7}},
		[]index.Symbol{a, b}, edges, map[string]int{"f.c": 2})
	regs := []engine.Registration{{
		SQLName: "a", Macro: "FUNCTION", Table: "aBuiltinFunc", File: "f.c", Line: 9,
		NArg: 1, NArgOK: true, Callbacks: map[string]string{"xFunc": "a"}, Guards: []string{"X"},
	}}

	for range 2 {
		if err := s.SaveIndex(ctx, "sqlite", ix, regs); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LoadIndex(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Engine != "sqlite" || got.Index.Root != "/repo" {
		t.Errorf("repo = %q %q", got.Engine, got.Index.Root)
	}
	if !reflect.DeepEqual(got.Index.Symbols, []index.Symbol{a, b}) {
		t.Errorf("symbols = %+v", got.Index.Symbols)
	}
	if !reflect.DeepEqual(got.Index.Edges, edges) || got.Index.ParseErrors["f.c"] != 2 {
		t.Errorf("edges = %+v, parse errors = %v", got.Index.Edges, got.Index.ParseErrors)
	}
	if !reflect.DeepEqual(got.Registrations, regs) {
		t.Errorf("registrations = %+v", got.Registrations)
	}
	if in := got.Index.Graph.In(a.ID); len(in) != 1 || in[0].From != b.ID {
		t.Logf("graph not built yet (task 1.6): In(a) = %+v", in)
	}
}
