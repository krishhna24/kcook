package characterize

import (
	"errors"
	"math"
	"reflect"
	"sort"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

func bundleOf(ids ...index.SymbolID) ContextBundle {
	var b ContextBundle
	for _, id := range ids {
		b.Items = append(b.Items, ContextItem{Symbol: index.Symbol{ID: id}})
	}
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestRecallMetric(t *testing.T) {
	b := bundleOf("a", "b", "c", "x", "a")
	b.Cut = []ContextItem{{Symbol: index.Symbol{ID: "d"}}}
	r := ContextRecall(b, []index.SymbolID{"d", "c", "b", "a"})
	if r.Truth != 4 || r.Context != 4 || r.Hits != 3 {
		t.Fatalf("counts: %+v", r)
	}
	if !near(r.Recall, 0.75) || !near(r.Precision, 0.75) || !near(r.F1, 0.75) {
		t.Errorf("ratios: %+v", r)
	}
	if !reflect.DeepEqual(r.Missed, []index.SymbolID{"d"}) || !reflect.DeepEqual(r.Extra, []index.SymbolID{"x"}) {
		t.Errorf("cut items do not count as recalled: missed %v extra %v", r.Missed, r.Extra)
	}
	r = ContextRecall(bundleOf("a"), []index.SymbolID{"a", "b", "c", "d"})
	if !near(r.Recall, 0.25) || !near(r.Precision, 1) || !near(r.F1, 0.4) {
		t.Errorf("1 of 4: %+v", r)
	}
}

func TestRecallEmptySets(t *testing.T) {
	cases := []struct {
		ctx, truth []index.SymbolID
		r, p, f1   float64
	}{
		{nil, nil, 1, 1, 1},
		{nil, []index.SymbolID{"a"}, 0, 1, 0},
		{[]index.SymbolID{"a"}, nil, 1, 0, 0},
		{[]index.SymbolID{"a"}, []index.SymbolID{"b"}, 0, 0, 0},
	}
	for _, c := range cases {
		r := ContextRecall(bundleOf(c.ctx...), c.truth)
		if !near(r.Recall, c.r) || !near(r.Precision, c.p) || !near(r.F1, c.f1) || math.IsNaN(r.F1) {
			t.Errorf("ctx=%v truth=%v: %+v, want R=%v P=%v F1=%v", c.ctx, c.truth, r, c.r, c.p, c.f1)
		}
		if r.Missed == nil || r.Extra == nil {
			t.Errorf("Missed/Extra should be non-nil (stable JSON): %+v", r)
		}
	}
}

func TestRecallMaskedSymbols(t *testing.T) {
	f := loadFixture(t)
	got := MaskedSymbols(f.ix, f.regs, Request{Mask: []string{"dateFunc", "instrFunc"}})
	var keys []string
	for _, s := range got {
		keys = append(keys, s.File+":"+s.Name)
	}
	if want := []string{date + ":dateFunc", fn + ":instrFunc"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("MaskedSymbols = %v, want %v", keys, want)
	}
	if got := MaskedSymbols(f.ix, nil, Request{Mask: []string{"dateFunc"}}); len(got) != 2 {
		t.Errorf("no registration rows: every KindFunc named dateFunc, got %d", len(got))
	}
}

var instrTruth = []string{
	hdr + ":SQLITE_BLOB", hdr + ":SQLITE_NULL", hdr + ":UNUSED_PARAMETER", hdr + ":sqlite3_context",
	hdr + ":sqlite3_result_error_nomem", hdr + ":sqlite3_result_int", hdr + ":sqlite3_value",
	hdr + ":sqlite3_value_blob", hdr + ":sqlite3_value_bytes", hdr + ":sqlite3_value_dup",
	hdr + ":sqlite3_value_free", hdr + ":sqlite3_value_text", hdr + ":sqlite3_value_type",
}

func TestRecallGroundTruth(t *testing.T) {
	f := loadFixture(t)
	masked := MaskedSymbols(f.ix, f.regs, loadTaskReq(t, "instr"))
	raw, err := GroundTruth(f.ix, masked, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(append([]string{}, instrTruth...), ext+":N"); !reflect.DeepEqual(f.keys(raw), sortedCopy(want)) {
		t.Errorf("unscoped truth:\n got %v\nwant %v", f.keys(raw), sortedCopy(want))
	}
	dropExt := func(e index.Edge) (index.Edge, Verdict) {
		if s, _ := f.ix.Symbol(e.To); s.File == ext {
			return e, Drop
		}
		return e, Keep
	}
	scoped, err := GroundTruth(f.ix, masked, dropExt)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.keys(scoped), instrTruth) {
		t.Errorf("scoped truth:\n got %v\nwant %v", f.keys(scoped), instrTruth)
	}
	if _, err := GroundTruth(f.ix, masked, func(e index.Edge) (index.Edge, Verdict) { return e, "" }); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("zero Verdict should surface as ErrNotImplemented, got %v", err)
	}
}

func TestEvalInstrRecall(t *testing.T) {
	f := loadFixture(t)
	req := loadTaskReq(t, "instr")
	related, err := FindRelated(req, f.regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	b, err := BuildContext(f.ix, f.src, req, related, ContextOptions{Hops: 1})
	notImplemented(t, err, "M2 task 2.4 (BuildContext)")
	truth, err := GroundTruth(f.ix, MaskedSymbols(f.ix, f.regs, req), func(e index.Edge) (index.Edge, Verdict) { return ScopeEdge(f.ix, e) })
	notImplemented(t, err, "M2 task 2.3 (ScopeEdge)")
	if !reflect.DeepEqual(f.keys(truth), instrTruth) {
		t.Fatalf("scoped ground truth:\n got %v\nwant %v", f.keys(truth), instrTruth)
	}
	r := ContextRecall(b, truth)
	t.Logf("instr: recall %d/%d = %.3f, precision %d/%d = %.3f", r.Hits, r.Truth, r.Recall, r.Hits, r.Context, r.Precision)
	if r.Hits != 11 || r.Truth != 13 || r.Context != 18 {
		t.Errorf("hits/truth/context = %d/%d/%d, want 11/13/18", r.Hits, r.Truth, r.Context)
	}
	if want := []string{hdr + ":sqlite3_value_dup", hdr + ":sqlite3_value_free"}; !reflect.DeepEqual(f.keys(r.Missed), want) {
		t.Errorf("missed %v, want %v (only instrFunc uses them)", f.keys(r.Missed), want)
	}
	for _, id := range b.IDs() {
		if s, _ := f.ix.Symbol(id); s.Name == "instrFunc" || s.File == ext {
			t.Errorf("context leaked %s:%s", s.File, s.Name)
		}
	}
}

func sortedCopy(xs []string) []string {
	out := append([]string(nil), xs...)
	sort.Strings(out)
	return out
}
