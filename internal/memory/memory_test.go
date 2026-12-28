package memory

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/validate"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func stage(s validate.Stage, st validate.Status) validate.StageResult {
	return validate.StageResult{Stage: s, Level: s.Level(), Status: st}
}

func full() validate.Report {
	return validate.Report{Verdict: validate.VerdictPass, Stages: []validate.StageResult{
		stage(validate.StageSyntax, validate.StatusPass), stage(validate.StageCompliance, validate.StatusPass),
		stage(validate.StageBuild, validate.StatusPass), stage(validate.StageSQL, validate.StatusPass),
		stage(validate.StageTestfixture, validate.StatusSkip),
	}}
}

func l1Only() validate.Report {
	return validate.Report{Verdict: validate.VerdictIncomplete, Stages: []validate.StageResult{
		stage(validate.StageSyntax, validate.StatusPass), stage(validate.StageCompliance, validate.StatusSkip),
		stage(validate.StageBuild, validate.StatusSkip), stage(validate.StageSQL, validate.StatusSkip),
	}}
}

func TestGate(t *testing.T) {
	if ok, why := DefaultGate.Check(full()); !ok {
		t.Fatalf("full pass rejected: %s", why)
	}
	if ok, _ := DefaultGate.Check(l1Only()); ok {
		t.Fatal("an L1-only pass must not pass the L3 gate")
	}
	strict := Gate{MinLevel: validate.L3, Require: []validate.Stage{validate.StageTestfixture}}
	if ok, why := strict.Check(full()); ok {
		t.Fatal("skipped testfixture passed a gate that requires it")
	} else {
		t.Log(why)
	}
	rep := full()
	rep.Verdict = validate.VerdictFail
	if ok, _ := DefaultGate.Check(rep); ok {
		t.Fatal("failed verdict passed")
	}
}

func TestChangesStats(t *testing.T) {
	cases := []struct {
		counts []int
		n      int
		want   bool
	}{
		{nil, 5, true},
		{[]int{5}, 5, false},
		{[]int{5}, 3, true},
		{[]int{3, 9}, 9, true},
		{[]int{3, 5, 9}, 5, false},
		{[]int{3, 5, 9}, 12, true},
	}
	for _, c := range cases {
		if got, why := ChangesStats(c.counts, c.n); got != c.want {
			t.Errorf("ChangesStats(%v, %d) = %v (%s), want %v", c.counts, c.n, got, why, c.want)
		}
	}
}

func sol(name string, tools int, refs ...string) Solution {
	return Solution{
		SQLName: name, Category: "scalar", SigShape: SigShape([]int{2}, []string{"text", "text"}, "integer"),
		RefNames: refs, ToolCalls: tools, Code: "static void " + name + "Func(){}", Trajectory: []string{"synthesize", "validate"},
	}
}

func TestOfferAndRetrieve(t *testing.T) {
	ctx := context.Background()
	m := New(openStore(t), DefaultGate)

	if d, err := m.Offer(ctx, sol("instr", 6), l1Only()); err != nil || d.Stored {
		t.Fatalf("L1-only offer stored: %+v %v", d, err)
	}
	for _, s := range []Solution{sol("instr", 6, "sqlite3_value_text"), sol("hex", 3), sol("glob", 9, "sqlite3_value_text", "patternCompare"), sol("like", 6)} {
		d, err := m.Offer(ctx, s, full())
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %+v", s.SQLName, d)
		if s.SQLName == "like" && d.Stored {
			t.Error("like (6 tools) leaves min/median/max of {3,6,9} unchanged and must be rejected")
		}
		if s.SQLName != "like" && !d.Stored {
			t.Errorf("%s rejected: %s", s.SQLName, d.Reason)
		}
	}
	other := sol("abs", 2)
	other.Category = "aggregate"
	if _, err := m.Offer(ctx, other, full()); err != nil {
		t.Fatal(err)
	}

	hits, err := m.Retrieve(ctx, Query{Category: "scalar", SigShape: sol("x", 0).SigShape, RefNames: []string{"sqlite3_value_text", "patternCompare"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || hits[0].SQLName != "glob" {
		t.Fatalf("hits %+v", hits)
	}
	hits, _ = m.Retrieve(ctx, Query{Category: "scalar", Exclude: "instr"})
	for _, h := range hits {
		if h.SQLName == "instr" {
			t.Fatal("excluded function retrieved")
		}
	}
	if _, err := m.Offer(ctx, sol("rtrim", 1), full()); err != nil {
		t.Fatal(err)
	}
	hits, _ = m.Retrieve(ctx, Query{Category: "scalar", K: 3})
	got := map[string]string{}
	for _, h := range hits {
		got[h.Why] = h.SQLName
	}
	if got["min"] != "rtrim" || got["median"] != "hex" || got["max"] != "glob" {
		t.Fatalf("min/median/max picks %v", got)
	}
}

func TestFixMemory(t *testing.T) {
	ctx := context.Background()
	m := New(openStore(t), DefaultGate)
	fixes := []Fix{{Kind: validate.KindUndeclared, Category: "scalar", Failure: "sqlite3_value_txt undeclared", Change: "-txt\n+text"}}
	if n, why, err := m.OfferFixes(ctx, fixes, l1Only()); err != nil || n != 0 {
		t.Fatalf("fixes stored without the gate: %d %s %v", n, why, err)
	}
	if n, _, err := m.OfferFixes(ctx, fixes, full()); err != nil || n != 1 {
		t.Fatalf("stored %d %v", n, err)
	}
	got, err := m.Fixes(ctx, validate.KindUndeclared, "scalar", 2)
	if err != nil || len(got) != 1 || got[0].Fix != "-txt\n+text" {
		t.Fatalf("fixes %+v %v", got, err)
	}
	if got, _ := m.Fixes(ctx, validate.KindWrongResult, "scalar", 2); len(got) != 0 {
		t.Fatal("fix memory is keyed by kind")
	}
}
