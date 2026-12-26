package characterize

import (
	"reflect"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

type relSummary struct {
	SQLName  string
	Aliases  []string
	NArgs    []int
	Line     int
	Score    int
	Reasons  []Reason
	Callback string
}

func summarize(f *fixture, rs []RelatedFunction) []relSummary {
	out := make([]relSummary, len(rs))
	for i, r := range rs {
		out[i] = relSummary{r.SQLName, nilIfEmpty(r.Aliases), r.NArgs, r.Registration.Line, r.Score, r.Reasons, f.key(r.Callbacks["xFunc"])}
	}
	return out
}

var (
	allReasons = []Reason{ReasonSameMacro, ReasonSameTable, ReasonSameCategory, ReasonSameNArg}
	macroTable = []Reason{ReasonSameMacro, ReasonSameTable, ReasonSameCategory}
)

func TestRelatedYearweek(t *testing.T) {
	f := loadFixture(t)
	got, err := FindRelated(loadTaskReq(t, "yearweek"), f.regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	want := []relSummary{
		{"date", nil, []int{-1}, 116, 6, allReasons, date + ":dateFunc"},
		{"julianday", nil, []int{-1}, 115, 6, allReasons, date + ":juliandayFunc"},
		{"timediff", nil, []int{2}, 117, 5, macroTable, date + ":timediffFunc"},
		{"current_date", nil, []int{0}, 118, 2, []Reason{ReasonSameTable, ReasonSameCategory}, date + ":cdateFunc"},
		{"printf", nil, []int{-1}, 151, 1, []Reason{ReasonSameCategory, ReasonSameNArg}, fn + ":printfFunc"},
	}
	if s := summarize(f, got); !reflect.DeepEqual(s, want) {
		t.Errorf("FindRelated(yearweek):\n got %+v\nwant %+v", s, want)
	}
	for _, r := range got {
		if r.Category != Scalar || len(r.Missing) != 0 {
			t.Errorf("%s: category %q missing %v", r.SQLName, r.Category, r.Missing)
		}
	}
}

func TestRelatedInstr(t *testing.T) {
	f := loadFixture(t)
	got, err := FindRelated(loadTaskReq(t, "instr"), f.regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	want := []relSummary{
		{"nullif", nil, []int{2}, 156, 6, allReasons, fn + ":nullifFunc"},
		{"substr", []string{"substring"}, []int{2, 3}, 153, 6, allReasons, fn + ":substrFunc"},
		{"hex", nil, []int{1}, 152, 5, macroTable, fn + ":hexFunc"},
		{"length", nil, []int{1}, 149, 5, macroTable, fn + ":lengthFunc"},
		{"printf", nil, []int{-1}, 151, 5, macroTable, fn + ":printfFunc"},
		{"timediff", nil, []int{2}, 117, 1, []Reason{ReasonSameCategory, ReasonSameNArg}, date + ":timediffFunc"},
	}
	if s := summarize(f, got); !reflect.DeepEqual(s, want) {
		t.Errorf("FindRelated(instr):\n got %+v\nwant %+v", s, want)
	}
}

func TestRelatedSameNamedStatic(t *testing.T) {
	f := loadFixture(t)
	if first := f.ix.Lookup("dateFunc")[0]; first.File != ext {
		t.Fatalf("fixture changed: Lookup(dateFunc)[0] is %s, the test needs the ext copy first", first.File)
	}
	got, err := FindRelated(loadTaskReq(t, "yearweek"), f.regs, f.ix, RelatedOptions{MaxRelated: 1})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	if len(got) != 1 || got[0].SQLName != "date" {
		t.Fatalf("MaxRelated=1: got %+v", summarize(f, got))
	}
	if id := got[0].Callbacks["xFunc"]; id != f.id(t, date+":dateFunc") {
		t.Errorf("date's xFunc resolved to %s, want src/date.c:dateFunc", f.key(id))
	}
}

func TestRelatedCallbacksAndMissing(t *testing.T) {
	f := loadFixture(t)
	regs := append(append([]engine.Registration(nil), f.regs...),
		reg(fn, "aWindowFuncs", "WINDOWFUNCX", "row_number", 0, 999, nil,
			map[string]string{
				"xStep": "row_numberStepFunc", "xFinal": "row_numberValueFunc",
				"xValue": "row_numberValueFunc", "xInverse": "noopStepFunc",
			}),
		reg(fn, "aBuiltinFunc", "INLINE_FUNC", "coalesce", -1, 998, nil, map[string]string{}),
	)
	req := Request{Name: "avg", Category: Aggregate, NArgs: []int{1}, Hints: Hints{Macro: "WAGGREGATE"}}
	got, err := FindRelated(req, regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	if len(got) != 1 || got[0].SQLName != "sum" || got[0].Score != 4 {
		t.Fatalf("aggregate siblings of avg/1: %+v", got)
	}
	cb := got[0].Callbacks
	if len(cb) != 3 || cb["xStep"] != f.id(t, fn+":sumStep") || cb["xFinal"] != f.id(t, fn+":sumFinalize") ||
		cb["xValue"] != f.id(t, fn+":sumFinalize") {
		t.Errorf("sum callbacks: %v", cb)
	}

	win := Request{Name: "rank", Category: Window, NArgs: []int{0}}
	got, err = FindRelated(win, regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	if len(got) != 1 || got[0].SQLName != "row_number" || len(got[0].Callbacks) != 0 ||
		!reflect.DeepEqual(got[0].Missing, []string{"xFinal", "xInverse", "xStep", "xValue"}) {
		t.Errorf("row_number: %+v", got)
	}

	scalar := Request{Name: "zzz", Category: Scalar, NArgs: []int{7}}
	got, err = FindRelated(scalar, regs, f.ix, RelatedOptions{})
	notImplemented(t, err, "M2 task 2.2 (FindRelated)")
	if len(got) != 0 {
		t.Errorf("no hints and no nArg match: same_category alone must not relate anything, got %+v", summarize(f, got))
	}
}
