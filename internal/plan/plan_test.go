package plan

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestParseAndValidate(t *testing.T) {
	p, err := Parse([]byte(wire(goodPlan())))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, goodPlan()) {
		t.Fatalf("round trip: %+v", p)
	}
	if _, err := Parse([]byte(`{"strategy":"reuse-sibling","summary":"s","units":[],"extra":1}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := Parse([]byte(wire(goodPlan()) + `{}`)); err == nil {
		t.Fatal("trailing data accepted")
	}

	bad := goodPlan()
	bad.Strategy = "best-of-n"
	bad.Summary = " "
	bad.Units = append(bad.Units, bad.Units[0])
	bad.Units[0].Kind = "rewrite"
	bad.Units[0].Symbol = "not an ident"
	bad.Units[0].Registration = &Registration{Table: "a b", Line: ""}
	bad.Units[0].ReferencedSymbols = []string{""}
	bad.Units[0].Description = ""
	bad.Units[0].File = ""
	err = bad.Validate()
	for _, want := range []string{"unknown strategy", "summary is empty", "kind", "not a C identifier", "registration table", "registration line", "referenced_symbols[0]", "description is empty", "file is empty"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	dup := goodPlan()
	dup.Units = append(dup.Units, dup.Units[0])
	if err := dup.Validate(); err == nil || !strings.Contains(err.Error(), "appears twice") {
		t.Errorf("duplicate unit: %v", err)
	}
	noReg := goodPlan()
	noReg.Units[0].Registration = nil
	if err := noReg.Validate(); err == nil || !strings.Contains(err.Error(), "registers") {
		t.Errorf("no registration: %v", err)
	}
	if err := (Plan{Strategy: ReuseSibling, Summary: "s"}).Validate(); err == nil || !strings.Contains(err.Error(), "no units") {
		t.Errorf("no units: %v", err)
	}
}

func TestPlanFileRoundTripAndID(t *testing.T) {
	p := goodPlan()
	id := p.ID()
	p.Meta = &Meta{Model: DefaultModel, Edited: true}
	if p.ID() != id {
		t.Fatal("Meta changes the ID")
	}
	q, err := ParseFile(p.JSON())
	if err != nil || !reflect.DeepEqual(p, q) {
		t.Fatalf("%+v %v", q, err)
	}
	p.Units[0].Steps = append(p.Units[0].Steps, "x")
	if p.ID() == id || len(id) != 12 {
		t.Fatal("ID does not track content")
	}
}

func TestSchemaMatchesStructs(t *testing.T) {
	var s map[string]any
	if err := json.Unmarshal(Schema, &s); err != nil {
		t.Fatal(err)
	}
	checkObject(t, "plan", s, reflect.TypeFor[body]())
	unit := s["properties"].(map[string]any)["units"].(map[string]any)["items"].(map[string]any)
	checkObject(t, "unit", unit, reflect.TypeFor[Unit]())
	regAny := unit["properties"].(map[string]any)["registration"].(map[string]any)["anyOf"].([]any)
	checkObject(t, "registration", regAny[0].(map[string]any), reflect.TypeFor[Registration]())

	enum := s["properties"].(map[string]any)["strategy"].(map[string]any)["enum"].([]any)
	var got, want []string
	for _, e := range enum {
		got = append(got, e.(string))
	}
	for _, st := range AllStrategies {
		want = append(want, string(st.ID))
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("strategy enum %v, want %v", got, want)
	}

	forbidden := []string{`"oneOf"`, `"not"`, `"minimum"`, `"maximum"`, `"multipleOf"`, `"maxItems"`, `"nullable"`, `"additionalProperties": true`}
	for _, f := range forbidden {
		if strings.Contains(string(Schema), f) {
			t.Errorf("schema uses %s", f)
		}
	}
}

func checkObject(t *testing.T, name string, s map[string]any, typ reflect.Type) {
	t.Helper()
	if s["type"] != "object" || s["additionalProperties"] != false {
		t.Errorf("%s: want type object with additionalProperties false", name)
	}
	props := s["properties"].(map[string]any)
	req := map[string]bool{}
	for _, r := range s["required"].([]any) {
		req[r.(string)] = true
	}
	var fields []string
	for field := range typ.Fields() {
		tag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		fields = append(fields, tag)
		if _, ok := props[tag]; !ok {
			t.Errorf("%s: field %s missing from schema", name, tag)
		}
		if !req[tag] {
			t.Errorf("%s: field %s not required", name, tag)
		}
	}
	if len(props) != len(fields) {
		t.Errorf("%s: schema has %d properties, struct has %d fields", name, len(props), len(fields))
	}
}

func TestDiff(t *testing.T) {
	a := goodPlan()
	if d := Diff(a, a); d != "" {
		t.Fatalf("self diff = %q", d)
	}
	b := helperPlan()
	d := Diff(a, b)
	for _, want := range []string{
		"strategy: reuse-sibling → newhelper-scratch",
		"summary:",
		"+ src/date.c isoWeek (new)",
		"~ src/date.c yearweekFunc",
		"referenced_symbols: +isoWeek -computeYMD() -struct DateTime",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("diff lacks %q:\n%s", want, d)
		}
	}
	c := goodPlan()
	c.Units[0].Steps = c.Units[0].Steps[:1]
	c.Units[0].Steps[0] = "changed"
	c.Units[0].Registration = nil
	c.Units[0].Kind = KindModify
	d = Diff(a, c)
	for _, want := range []string{`kind: "new" → "modify"`, `steps[0]: "isDate into a DateTime" → "changed"`, `steps[2]: - "format and return"`, "registration: \"aDateTimeFuncs: PURE_DATE", `→ "none"`} {
		if !strings.Contains(d, want) {
			t.Errorf("diff lacks %q:\n%s", want, d)
		}
	}
	if d := Diff(c, a); !strings.Contains(d, `steps[1]: + "computeYMD"`) {
		t.Errorf("added step:\n%s", d)
	}
	if d := Diff(a, Plan{Strategy: a.Strategy, Summary: a.Summary}); !strings.Contains(d, "- src/date.c yearweekFunc") {
		t.Errorf("removed unit:\n%s", d)
	}
}

func TestPickStrategies(t *testing.T) {
	s, err := pickStrategies(0, nil)
	if err != nil || len(s) != DefaultN || s[0].ID != ReuseSibling || s[1].ID != NewHelperScratch {
		t.Fatalf("%v %v", s, err)
	}
	if s[0].Helpers == s[1].Helpers || s[0].Template == s[1].Template {
		t.Fatal("first two strategies are not maximally different")
	}
	if _, err := pickStrategies(5, nil); err == nil {
		t.Fatal("N > strategies accepted")
	}
	if _, err := pickStrategies(0, []StrategyID{ReuseScratch, ReuseScratch}); err == nil {
		t.Fatal("duplicate strategy accepted")
	}
	if _, err := pickStrategies(0, []StrategyID{"nope"}); err == nil {
		t.Fatal("unknown strategy accepted")
	}
	if s, err := pickStrategies(1, []StrategyID{NewHelperSibling}); err != nil || len(s) != 1 || s[0].ID != NewHelperSibling {
		t.Fatalf("explicit: %v %v", s, err)
	}
}
