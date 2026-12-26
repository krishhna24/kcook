package characterize

import (
	"reflect"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

func relatedFor(t *testing.T, f *fixture, scores map[string]int, names ...string) []RelatedFunction {
	t.Helper()
	var out []RelatedFunction
	for _, n := range names {
		found := false
		for _, r := range f.regs {
			if r.SQLName != n {
				continue
			}
			cbs := map[string]index.SymbolID{}
			for role, cb := range r.Callbacks {
				cbs[role] = f.id(t, r.File+":"+cb)
			}
			out = append(out, RelatedFunction{
				SQLName: n, Registration: r, Category: CategoryOf(r),
				NArgs: []int{r.NArg}, Score: scores[n], Callbacks: cbs,
			})
			found = true
			break
		}
		if !found {
			t.Fatalf("no fixture row %q", n)
		}
	}
	return out
}

var (
	yearweekRelated = []string{"date", "julianday", "timediff", "current_date", "printf"}
	yearweekScores  = map[string]int{"date": 6, "julianday": 6, "timediff": 5, "current_date": 2, "printf": 1}
)

type itemSummary struct {
	Key    string
	Dist   int
	UsedBy string
}

func items(its []ContextItem) []itemSummary {
	out := make([]itemSummary, len(its))
	for i, it := range its {
		out[i] = itemSummary{it.Symbol.File + ":" + it.Symbol.Name, it.Dist, strings.Join(it.UsedBy, " ")}
	}
	return out
}

const (
	dateJulTd = "date julianday timediff"
	all5      = "current_date date julianday printf timediff"
)

var yearweekItems = []itemSummary{
	{hdr + ":sqlite3_context", 1, all5},
	{hdr + ":sqlite3_value", 1, all5},
	{hdr + ":sqlite3_value_text", 1, "date julianday printf timediff"},
	{date + ":DateTime", 1, dateJulTd},
	{hdr + ":SQLITE_TRANSIENT", 1, "date printf timediff"},
	{date + ":isDate", 1, dateJulTd},
	{hdr + ":sqlite3_result_text", 1, "date printf timediff"},
	{hdr + ":UNUSED_PARAMETER", 1, "current_date timediff"},
	{date + ":computeYMD", 1, "date timediff"},
	{hdr + ":SQLITE_NULL", 2, dateJulTd},
	{date + ":parseDateOrTime", 2, dateJulTd},
	{hdr + ":sqlite3_value_type", 2, dateJulTd},
	{date + ":computeJD", 1, "julianday"},
	{hdr + ":sqlite3_result_double", 1, "julianday"},
	{hdr + ":i64", 2, "julianday"},
}

func buildYearweek(t *testing.T, f *fixture, req Request, opts ContextOptions) ContextBundle {
	t.Helper()
	b, err := BuildContext(f.ix, f.src, req, relatedFor(t, f, yearweekScores, yearweekRelated...), opts)
	notImplemented(t, err, "M2 task 2.4 (BuildContext; needs ScopeEdge, 2.3, and ApplyBudget, 2.5)")
	return b
}

func TestContextYearweek(t *testing.T) {
	f := loadFixture(t)
	b := buildYearweek(t, f, loadTaskReq(t, "yearweek"), ContextOptions{})
	if got := items(b.Items); !reflect.DeepEqual(got, yearweekItems) {
		t.Errorf("items:\n%s", diffItems(got, yearweekItems))
	}
	if len(b.Cut) != 0 {
		t.Errorf("unbudgeted bundle cut %d items", len(b.Cut))
	}
	wantScoped := []ScopeNote{
		{FromName: "computeJD", FromFile: date, ToName: "i64", ToFile: ext, NewFile: hdr, Verdict: Rebound},
		{FromName: "dateFunc", FromFile: date, ToName: "Y", ToFile: ext, Verdict: Drop},
	}
	if !reflect.DeepEqual(b.Scoped, wantScoped) {
		t.Errorf("scoped:\n got %+v\nwant %+v", b.Scoped, wantScoped)
	}
	total := 0
	for _, it := range b.Items {
		total += it.Tokens
		if it.Body != "" {
			t.Errorf("%s: no bodies were requested", it.Symbol.Name)
		}
		if it.Tokens != EstimateTokens(it.Decl) {
			t.Errorf("%s: Tokens = %d, want EstimateTokens(Decl) = %d", it.Symbol.Name, it.Tokens, EstimateTokens(it.Decl))
		}
	}
	if b.Tokens != total || b.Budget != (Budget{}) {
		t.Errorf("Tokens = %d (sum %d), Budget = %+v", b.Tokens, total, b.Budget)
	}
	decl := map[string]string{}
	for _, it := range b.Items {
		decl[it.Symbol.Name] = it.Decl
	}
	for name, want := range map[string]string{
		"isDate":             "static int isDate(sqlite3_context *context, int argc, sqlite3_value **argv, DateTime *p);",
		"SQLITE_NULL":        "#define SQLITE_NULL 5",
		"DateTime":           "typedef struct DateTime DateTime;",
		"i64":                "typedef long long int i64;",
		"sqlite3_value_type": "int sqlite3_value_type(sqlite3_value*);",
	} {
		if decl[name] != want {
			t.Errorf("Decl(%s) = %q, want %q", name, decl[name], want)
		}
	}
}

func TestContextFanIn(t *testing.T) {
	f := loadFixture(t)
	req := loadTaskReq(t, "yearweek")
	if b := buildYearweek(t, f, req, ContextOptions{MaxFanIn: 3}); !reflect.DeepEqual(items(b.Items), yearweekItems) {
		t.Errorf("MaxFanIn 3 = isDate's fan-in: nothing should change:\n%s", diffItems(items(b.Items), yearweekItems))
	}
	b := buildYearweek(t, f, req, ContextOptions{MaxFanIn: 2})
	want := []itemSummary{
		{hdr + ":sqlite3_context", 1, all5},
		{hdr + ":sqlite3_value", 1, all5},
		{date + ":DateTime", 1, dateJulTd},
		{hdr + ":SQLITE_TRANSIENT", 1, "date printf timediff"},
		{date + ":isDate", 1, dateJulTd},
		{hdr + ":sqlite3_result_text", 1, "date printf timediff"},
		{hdr + ":UNUSED_PARAMETER", 1, "current_date timediff"},
		{date + ":computeYMD", 1, "date timediff"},
		{date + ":computeJD", 1, "julianday"},
		{hdr + ":sqlite3_result_double", 1, "julianday"},
		{hdr + ":sqlite3_value_text", 1, "printf"},
		{hdr + ":i64", 2, "julianday"},
	}
	if got := items(b.Items); !reflect.DeepEqual(got, want) {
		t.Errorf("MaxFanIn 2:\n%s", diffItems(got, want))
	}
}

func TestContextHops(t *testing.T) {
	f := loadFixture(t)
	b := buildYearweek(t, f, loadTaskReq(t, "yearweek"), ContextOptions{Hops: 1})
	for _, it := range b.Items {
		if it.Dist != 1 {
			t.Errorf("Hops 1: %s at distance %d", it.Symbol.Name, it.Dist)
		}
	}
	if len(b.Items) != 11 {
		t.Errorf("Hops 1: %d items, want 11:\n%+v", len(b.Items), items(b.Items))
	}
	if len(b.Scoped) != 1 || b.Scoped[0].ToName != "Y" {
		t.Errorf("Hops 1: computeJD is never expanded, so only dateFunc -> Y is scoped: %+v", b.Scoped)
	}
}

func TestContextBodiesOnDemand(t *testing.T) {
	f := loadFixture(t)
	b := buildYearweek(t, f, loadTaskReq(t, "yearweek"), ContextOptions{Bodies: []string{"isDate", "SQLITE_NULL"}})
	for _, it := range b.Items {
		switch it.Symbol.Name {
		case "isDate":
			want, _ := SymbolText(f.src, it.Symbol)
			if it.Body != want || !strings.Contains(it.Body, "parseDateOrTime((const char*)z, p)") {
				t.Errorf("isDate body = %q", it.Body)
			}
			if it.Tokens != EstimateTokens(it.Decl)+EstimateTokens(it.Body) {
				t.Errorf("isDate tokens = %d", it.Tokens)
			}
		default:
			if it.Body != "" {
				t.Errorf("%s: body only for KindFunc items named in Bodies, got %q", it.Symbol.Name, it.Body)
			}
		}
	}
}

func TestContextBudget(t *testing.T) {
	f := loadFixture(t)
	b := buildYearweek(t, f, loadTaskReq(t, "yearweek"), ContextOptions{Budget: Budget{MaxTokens: 52}})
	var kept []string
	for _, it := range b.Items {
		kept = append(kept, it.Symbol.Name)
	}
	want := []string{"sqlite3_context", "sqlite3_value", "sqlite3_value_text", "DateTime", "SQLITE_NULL"}
	if !reflect.DeepEqual(kept, want) || b.Tokens != 52 {
		t.Errorf("kept %v (%d tokens), want %v (52 tokens)", kept, b.Tokens, want)
	}
	if len(b.Items)+len(b.Cut) != len(yearweekItems) || b.Budget.MaxTokens != 52 {
		t.Errorf("items %d + cut %d != %d; budget %+v", len(b.Items), len(b.Cut), len(yearweekItems), b.Budget)
	}
	if len(b.Cut) > 0 && b.Cut[0].Symbol.Name != "SQLITE_TRANSIENT" {
		t.Errorf("Cut is in rank order: first = %s, want SQLITE_TRANSIENT", b.Cut[0].Symbol.Name)
	}
}

func TestContextMask(t *testing.T) {
	f := loadFixture(t)
	req := loadTaskReq(t, "yearweek")
	req.Mask = []string{"isDate"}
	b := buildYearweek(t, f, req, ContextOptions{})
	for _, it := range b.Items {
		if it.Symbol.Name == "isDate" || it.Symbol.Name == "parseDateOrTime" {
			t.Errorf("masked isDate leaked: %s in context", it.Symbol.Name)
		}
	}
}

func TestContextRootsAreNotItems(t *testing.T) {
	f := loadFixture(t)
	b := buildYearweek(t, f, loadTaskReq(t, "yearweek"), ContextOptions{})
	for _, it := range b.Items {
		if strings.HasSuffix(it.Symbol.Name, "Func") {
			t.Errorf("callback %s is an item", it.Symbol.Name)
		}
		if it.Symbol.Name == "computeYMD" && strings.Contains(strings.Join(it.UsedBy, " "), "current_date") {
			t.Errorf("computeYMD used by current_date through the dateFunc root")
		}
	}
}

func diffItems(got, want []itemSummary) string {
	var b strings.Builder
	n := max(len(want), len(got))
	for i := range n {
		var g, w itemSummary
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		mark := "  "
		if g != w {
			mark = "!="
		}
		b.WriteString(mark + " got " + sprintItem(g) + "   want " + sprintItem(w) + "\n")
	}
	return b.String()
}

func sprintItem(s itemSummary) string {
	if s.Key == "" {
		return "(none)"
	}
	return s.Key + " d=" + string(rune('0'+s.Dist)) + " [" + s.UsedBy + "]"
}
