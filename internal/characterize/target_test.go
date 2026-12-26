package characterize

import (
	"reflect"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

func TestTargetFiles(t *testing.T) {
	f := loadFixture(t)
	got := RankTargetFiles(relatedFor(t, f, yearweekScores, yearweekRelated...))
	want := []TargetFile{
		{Path: date, Tables: []string{"aDateTimeFuncs"}, Score: 19},
		{Path: fn, Tables: []string{"aBuiltinFunc"}, Score: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RankTargetFiles(yearweek) = %+v, want %+v (M2 task 2.6)", got, want)
	}

	rel := relatedFor(t, f, map[string]int{"length": 3, "date": 3, "printf": 0}, "length", "date", "printf")
	rel[2].Registration.Table = "aAnotherTable"
	got = RankTargetFiles(rel)
	want = []TargetFile{
		{Path: date, Tables: []string{"aDateTimeFuncs"}, Score: 3},
		{Path: fn, Tables: []string{"aAnotherTable", "aBuiltinFunc"}, Score: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ties: got %+v, want %+v", got, want)
	}

	if got := RankTargetFiles(nil); got == nil || len(got) != 0 {
		t.Errorf("no related: want an empty non-nil slice, got %#v", got)
	}
}

func TestTargetGuards(t *testing.T) {
	f := loadFixture(t)
	yw := loadTaskReq(t, "yearweek")
	rel := relatedFor(t, f, yearweekScores, yearweekRelated...)

	g := TargetGuards(f.ix, yw, rel, date)
	if !reflect.DeepEqual(g.Registration, dtGuard) || !reflect.DeepEqual(g.Callback, dtGuard) {
		t.Errorf("yearweek in src/date.c: %+v, want both %q (M2 task 2.6)", g, dtGuard)
	}

	g = TargetGuards(f.ix, loadTaskReq(t, "instr"), relatedFor(t, f, nil, "length", "hex"), fn)
	if len(g.Registration) != 0 || len(g.Callback) != 0 {
		t.Errorf("instr in src/func.c: no guards, got %+v", g)
	}

	rel = relatedFor(t, f, nil, "julianday", "date", "timediff")
	rel[0].Registration.Guards = []string{"!SQLITE_OMIT_DATETIME_FUNCS", "SQLITE_ENABLE_X"}
	rel[1].Registration.Guards = []string{"!SQLITE_OMIT_DATETIME_FUNCS", "SQLITE_ENABLE_X", "SQLITE_ENABLE_Y"}
	rel[2].Registration.Guards = []string{"SQLITE_ENABLE_X", "!SQLITE_OMIT_DATETIME_FUNCS"}
	if g := TargetGuards(f.ix, Request{}, rel, date); len(g.Registration) != 0 {
		t.Errorf("no common prefix: want none, got %q", g.Registration)
	}
	if g := TargetGuards(f.ix, Request{}, rel[:2], date); !reflect.DeepEqual(g.Registration, []string{"!SQLITE_OMIT_DATETIME_FUNCS", "SQLITE_ENABLE_X"}) {
		t.Errorf("common prefix of two: %q", g.Registration)
	}

	rel = relatedFor(t, f, nil, "date", "length")
	rel[1].Registration.File = date
	if g := TargetGuards(f.ix, yw, rel, date); !reflect.DeepEqual(g.Registration, dtGuard) {
		t.Errorf("hint table aDateTimeFuncs should ignore the aBuiltinFunc row: %q", g.Registration)
	}
	if g := TargetGuards(f.ix, Request{}, rel, date); len(g.Registration) != 0 {
		t.Errorf("without the hint both rows count: want none, got %q", g.Registration)
	}

	rel = relatedFor(t, f, nil, "date", "julianday")
	rel[1].Callbacks = map[string]index.SymbolID{}
	if g := TargetGuards(f.ix, yw, rel, date); !reflect.DeepEqual(g.Callback, dtGuard) {
		t.Errorf("missing callback: Callback = %q", g.Callback)
	}
}
