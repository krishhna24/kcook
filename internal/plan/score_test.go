package plan

import (
	"math"
	"strings"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestScorePaperFormula(t *testing.T) {
	ix, regs := testIndex()
	plans := []Plan{goodPlan(), helperPlan(), badPlan()}
	s := Score(ix, regs, plans, ScoreOptions{})

	type want struct {
		v1, v2, v3 int
		r          float64
		kept       bool
	}
	wants := []want{{0, 0, 1, 1, true}, {0, 0, 2, 0.8, true}, {2, 2, 2, 0, false}}
	for k, w := range wants {
		g := s[k]
		if g.V1 != w.v1 || g.V2 != w.v2 || g.V3 != w.v3 || !near(g.R, w.r) || g.Kept != w.kept || !near(g.Penalty, 1-w.r) {
			t.Errorf("plan %d (%s): got v=%d/%d/%d R=%.3f penalty=%.3f kept=%v, want %+v\nissues: %+v",
				k, g.Strategy, g.V1, g.V2, g.V3, g.R, g.Penalty, g.Kept, w, g.Issues)
		}
		if g.PlanID != plans[k].ID() || g.Strategy != plans[k].Strategy {
			t.Errorf("plan %d: id/strategy %s %s", k, g.PlanID, g.Strategy)
		}
	}
	kinds := map[IssueKind]string{}
	for _, is := range s[2].Issues {
		kinds[is.Kind] = is.Name
	}
	for k, name := range map[IssueKind]string{IssueNotVisible: "isDate", IssueUnknownSymbol: "madeUpHelper", IssueWrongTable: "aDateTimeFuncs", IssueBadPath: "../outside.c"} {
		if kinds[k] != name {
			t.Errorf("issue %s = %q, want %q (all: %+v)", k, kinds[k], name, s[2].Issues)
		}
	}
	if Best(s) != 0 {
		t.Fatalf("best = %d", Best(s))
	}
	sum := Summary(s)
	if !strings.Contains(sum, "R (higher is better)") || strings.Index(sum, "reuse-sibling") > strings.Index(sum, "newhelper-scratch") || !strings.Contains(sum, "rejected") {
		t.Fatalf("summary:\n%s", sum)
	}
}

func TestScoreNormalizationEdgeCases(t *testing.T) {
	ix, regs := testIndex()
	s := Score(ix, regs, []Plan{badPlan()}, ScoreOptions{RelativeOnly: true})
	if !near(s[0].R, 1) || !s[0].Kept || s[0].V1 != 2 || s[0].Rejected != "" {
		t.Fatalf("single: %+v", s[0])
	}
	s = Score(ix, regs, []Plan{badPlan(), badPlan()}, ScoreOptions{})
	if !near(s[0].R, 1) || !near(s[1].R, 1) {
		t.Fatalf("equal: %+v", s)
	}
	if got := Score(ix, regs, nil, ScoreOptions{}); len(got) != 0 || Best(got) != -1 {
		t.Fatalf("empty: %v", got)
	}
	s = Score(ix, regs, []Plan{goodPlan(), helperPlan()}, ScoreOptions{Weights: Weights{Alpha: 0, Beta: 0, Gamma: 1}, Threshold: 0.9})
	if !near(s[1].R, 0) || s[1].Kept || !s[0].Kept {
		t.Fatalf("custom: %+v", s)
	}
	s = Score(ix, regs, []Plan{goodPlan(), badPlan()}, ScoreOptions{Threshold: -1, RelativeOnly: true})
	if !s[1].Kept {
		t.Fatal("negative threshold must keep everything the gate lets through")
	}
	if Best([]ScoreCard{{Kept: false}}) != -1 {
		t.Fatal("no kept plan: want -1")
	}
}

func TestScoreAbsoluteGate(t *testing.T) {
	ix, regs := testIndex()
	s := Score(ix, regs, []Plan{badPlan()}, ScoreOptions{})
	if !near(s[0].R, 1) || s[0].Kept || Best(s) != -1 {
		t.Fatalf("a lone bad plan must be rejected despite R = 1: %+v", s[0])
	}
	for _, want := range []string{"v1=2", "v2=2", "unknown_symbol madeUpHelper", "+1 more"} {
		if !strings.Contains(s[0].Rejected, want) {
			t.Errorf("reason %q lacks %q", s[0].Rejected, want)
		}
	}
	if r := Rejections(s); len(r) != 1 || !strings.HasPrefix(r[0], "reuse-scratch: v1=2") {
		t.Errorf("Rejections = %q", r)
	}
	s = Score(ix, regs, []Plan{badPlan(), badPlan()}, ScoreOptions{Threshold: -1})
	if s[0].Kept || s[1].Kept || Best(s) != -1 {
		t.Fatalf("equal bad plans: %+v", s)
	}
	p := goodPlan()
	p.Units[0].File = "src/nosuch.c"
	p.Units[0].ReferencedSymbols = []string{"sqlite3_result_text"}
	s = Score(ix, regs, []Plan{p}, ScoreOptions{})
	if s[0].V1 != 0 || s[0].V2 == 0 || s[0].Kept || !strings.Contains(s[0].Rejected, "missing_file") {
		t.Fatalf("wrong file: %+v", s[0])
	}
	s = Score(ix, regs, []Plan{goodPlan()}, ScoreOptions{})
	if !s[0].Kept || s[0].Rejected != "" || Best(s) != 0 {
		t.Fatalf("good plan: %+v", s[0])
	}
	recs := LogRecords("t", []Plan{badPlan()}, Score(ix, regs, []Plan{badPlan()}, ScoreOptions{}), ScoreOptions{}, time.Unix(0, 0))
	if recs[0].Rejected == "" || recs[0].Kept {
		t.Errorf("log record %+v", recs[0])
	}
}

func TestScoreMasked(t *testing.T) {
	ix, regs := testIndex()
	p := goodPlan()
	sym := p.Units[0].Symbol
	p.Units[0].Symbol = "dateFunc"
	p.Units[0].Registration.Line = strings.ReplaceAll(p.Units[0].Registration.Line, sym, p.Units[0].Symbol)
	s := Score(ix, regs, []Plan{p}, ScoreOptions{})
	if !hasIssue(s[0], IssueRedefinition) {
		t.Fatalf("unmasked: want a redefinition, got %+v", s[0].Issues)
	}
	s = Score(ix, regs, []Plan{p}, ScoreOptions{Masked: []string{p.Units[0].Symbol}})
	if hasIssue(s[0], IssueRedefinition) || !s[0].Kept {
		t.Fatalf("masked: %+v", s[0])
	}
}

func hasIssue(s ScoreCard, k IssueKind) bool {
	for _, is := range s.Issues {
		if is.Kind == k {
			return true
		}
	}
	return false
}

func TestScoreChecks(t *testing.T) {
	ix, regs := testIndex()
	cases := []struct {
		name string
		edit func(*Plan)
		kind IssueKind
	}{
		{"modify missing", func(p *Plan) { p.Units[0].Kind = KindModify }, IssueMissingTarget},
		{"redefine", func(p *Plan) {
			p.Units[0].Symbol = "dateFunc"
			p.Units[0].Registration.Line = "PURE_DATE(yearweek, -1, 0, 0, dateFunc),"
		}, IssueRedefinition},
		{"missing file", func(p *Plan) { p.Units[0].File = "src/nope.c" }, IssueMissingFile},
		{"absolute path", func(p *Plan) { p.Units[0].File = "/etc/passwd" }, IssueBadPath},
		{"unknown table", func(p *Plan) { p.Units[0].Registration.Table = "aNoSuchTable" }, IssueUnknownTable},
		{"bad macro", func(p *Plan) { p.Units[0].Registration.Line = "AGGREGATE(yearweek, -1, 0, 0, yearweekFunc)," }, IssueBadMacro},
		{"not a call", func(p *Plan) { p.Units[0].Registration.Line = "yearweekFunc" }, IssueBadMacro},
		{"wrong callback", func(p *Plan) { p.Units[0].Registration.Line = "PURE_DATE(yearweek, -1, 0, 0, otherFunc)," }, IssueBadCallback},
		{"malformed", func(p *Plan) { p.Units[0].ReferencedSymbols = []string{"a->b"} }, IssueMalformedRef},
		{"other TU static", func(p *Plan) { p.Units[0].ReferencedSymbols = []string{"instrFunc"} }, IssueNotVisible},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := goodPlan()
			tc.edit(&p)
			s := Score(ix, regs, []Plan{p}, ScoreOptions{})[0]
			found := false
			for _, is := range s.Issues {
				found = found || is.Kind == tc.kind
			}
			if !found {
				t.Fatalf("want %s, got %+v", tc.kind, s.Issues)
			}
			if v2Kinds[tc.kind] && s.V2 == 0 || !v2Kinds[tc.kind] && s.V1 == 0 {
				t.Fatalf("%s counted in the wrong term: v1=%d v2=%d", tc.kind, s.V1, s.V2)
			}
		})
	}
	p := goodPlan()
	p.Units = append(p.Units, Unit{File: hdr, Symbol: "sqlite3IsoWeek", Kind: KindNew, Description: "shared"})
	p.Units[0].ReferencedSymbols = []string{"sqlite3IsoWeek"}
	if s := Score(ix, regs, []Plan{p}, ScoreOptions{}); s[0].V1 != 0 || s[0].V2 != 0 {
		t.Fatalf("header-defined helper: %+v", s[0].Issues)
	}
	p = goodPlan()
	p.Units[0].Symbol, p.Units[0].Registration.Line = "sqlite3_value_text", "PURE_DATE(yearweek, -1, 0, 0, sqlite3_value_text),"
	if s := Score(ix, regs, []Plan{p}, ScoreOptions{}); s[0].V1 != 0 {
		t.Fatalf("proto must not count as a redefinition: %+v", s[0].Issues)
	}
}

func TestClean(t *testing.T) {
	ix, regs := testIndex()
	p := badPlan()
	p.Units[0].ReferencedSymbols = append(p.Units[0].ReferencedSymbols, "sqlite3_result_text()")
	s := Score(ix, regs, []Plan{p}, ScoreOptions{})[0]
	c := Clean(p, s)
	if len(c.Units) != 1 || c.Units[0].Symbol != "yearweekFunc" {
		t.Fatalf("units = %+v", c.Units)
	}
	if got := c.Units[0].ReferencedSymbols; len(got) != 1 || got[0] != "sqlite3_result_text()" {
		t.Fatalf("refs = %v", got)
	}
	d := Diff(p, c)
	if !strings.Contains(d, "- ../outside.c weekHelper") || !strings.Contains(d, "-isDate -madeUpHelper") {
		t.Fatalf("diff:\n%s", d)
	}
	if s2 := Score(ix, regs, []Plan{c}, ScoreOptions{})[0]; s2.V1 != 0 || s2.V2 != 1 {
		t.Fatalf("after clean: %+v", s2)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestLogRecords(t *testing.T) {
	ix, regs := testIndex()
	plans := []Plan{goodPlan(), badPlan()}
	plans[0].Meta = &Meta{Model: DefaultModel, PromptVersion: "v1", CassetteKey: "abc"}
	s := Score(ix, regs, plans, ScoreOptions{})
	recs := LogRecords("yearweek", plans, s, ScoreOptions{}, time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC))
	if len(recs) != 2 || !recs[0].Best || recs[1].Best || recs[0].CassetteKey != "abc" || recs[1].Kept ||
		recs[0].Time != "2026-12-29T10:00:00Z" || recs[0].Weights != DefaultWeights || recs[0].Threshold != DefaultThreshold || recs[0].Candidates != 2 {
		t.Fatalf("%+v", recs)
	}
	if recs[0].PlanID != plans[0].ID() || recs[0].R != s[0].R {
		t.Fatal("record does not match score")
	}
}
