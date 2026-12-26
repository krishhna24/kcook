package characterize

import (
	"reflect"
	"strings"
	"testing"
)

func TestTaskLoadYearweek(t *testing.T) {
	req := loadTaskReq(t, "yearweek")
	if req.Name != "yearweek" || req.Engine != "sqlite" || req.Category != Scalar {
		t.Errorf("header: %+v", req)
	}
	if !reflect.DeepEqual(req.NArgs, []int{-1}) {
		t.Errorf("NArgs = %v, want [-1] (variadic modifiers)", req.NArgs)
	}
	if req.Signature.Returns != TypeText || len(req.Signature.Args) != 2 || !req.Signature.Args[1].Variadic {
		t.Errorf("signature: %+v", req.Signature)
	}
	if req.Hints != (Hints{Macro: "PURE_DATE", Table: "aDateTimeFuncs"}) {
		t.Errorf("hints: %+v", req.Hints)
	}
	if len(req.Examples) != 6 || req.Examples[0].Expected != "2026-52" || req.Examples[0].Null {
		t.Errorf("examples[0]: %+v", req.Examples)
	}
	if e := req.Examples[4]; !e.Null || e.Expected != "" {
		t.Errorf("examples[4] should be NULL: %+v", e)
	}
	if strings.HasSuffix(req.Description, "\n") {
		t.Errorf("description should be trimmed: %q", req.Description)
	}
	if len(req.Mask) != 0 {
		t.Errorf("mask: %v", req.Mask)
	}
}

func TestTaskLoadInstr(t *testing.T) {
	req := loadTaskReq(t, "instr")
	if !reflect.DeepEqual(req.NArgs, []int{2}) || !reflect.DeepEqual(req.Mask, []string{"instrFunc"}) {
		t.Errorf("nargs=%v mask=%v", req.NArgs, req.Mask)
	}
	if !req.Masked("instrFunc") || req.Masked("instr") {
		t.Error("Masked() wrong")
	}
	if req.Examples[0].Expected != "3" {
		t.Errorf("expected values are strings as the CLI prints them: %+v", req.Examples[0])
	}
}

const minimalTask = `
name: f
engine: sqlite
category: scalar
signature: {args: [{name: x, type: integer}], returns: integer}
description: d
examples: [{sql: "SELECT f(1);", expected: "1"}]
`

func TestTaskValidation(t *testing.T) {
	if _, err := ParseTask([]byte(minimalTask)); err != nil {
		t.Fatalf("minimal task: %v", err)
	}
	cases := []struct {
		name, from, to, wantErr string
	}{
		{"bad name", "name: f", "name: F-1", "name"},
		{"engine", "engine: sqlite", "engine: postgres", "engine"},
		{"category", "category: scalar", "category: table", "category"},
		{"returns", "returns: integer}", "returns: float}", "returns"},
		{"arg type", "type: integer}]", "type: null}]", "valid argument type"},
		{"no examples", `examples: [{sql: "SELECT f(1);", expected: "1"}]`, "examples: []", "example"},
		{"missing expected", `expected: "1"}]`, `}]`, "no expected value"},
		{"unknown field", "description: d", "summary: d", "summary"},
		{"unknown example field", `expected: "1"}]`, `expected: "1", expect: "1"}]`, "expect"},
		{
			"variadic not last", "args: [{name: x, type: integer}]",
			"args: [{name: x, type: integer, variadic: true}, {name: y, type: text}]", "last argument",
		},
		{
			"required after optional", "args: [{name: x, type: integer}]",
			"args: [{name: x, type: integer, optional: true}, {name: y, type: text}]", "cannot follow",
		},
		{
			"duplicate arg", "args: [{name: x, type: integer}]",
			"args: [{name: x, type: integer}, {name: x, type: text}]", "duplicate",
		},
		{"bad mask", "description: d", "description: d\nmask: [\"not-c\"]", "mask"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := strings.Replace(minimalTask, c.from, c.to, 1)
			if src == minimalTask {
				t.Fatalf("test bug: %q not found", c.from)
			}
			_, err := ParseTask([]byte(src))
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("err = %v, want it to mention %q", err, c.wantErr)
			}
		})
	}
	if _, err := ParseTask(nil); err == nil {
		t.Error("empty document should fail")
	}
}

func TestTaskValidationReportsAll(t *testing.T) {
	_, err := ParseTask([]byte("name: X\nengine: e\ncategory: c\n"))
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"name", "engine", "category", "returns", "description", "example"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %q:\n%v", want, err)
		}
	}
}

func TestTaskNullExpected(t *testing.T) {
	for _, v := range []string{"null", "~"} {
		src := strings.Replace(minimalTask, `expected: "1"`, "expected: "+v, 1)
		task, err := ParseTask([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if !task.Examples[0].Null {
			t.Errorf("expected: %s should mean SQL NULL", v)
		}
	}
	task, err := ParseTask([]byte(strings.Replace(minimalTask, `expected: "1"`, `expected: "NULL"`, 1)))
	if err != nil || task.Examples[0].Null || task.Examples[0].Expected != "NULL" {
		t.Errorf("the quoted text 'NULL' is a string, not SQL NULL: %+v %v", task.Examples, err)
	}
}

func TestTaskSignature(t *testing.T) {
	text := func(n string) Arg { return Arg{Name: n, Type: TypeText} }
	opt := func(n string) Arg { return Arg{Name: n, Type: TypeInteger, Optional: true} }
	cases := []struct {
		sig  Signature
		want []int
		str  string
	}{
		{Signature{Returns: TypeText}, []int{0}, "f() -> text"},
		{Signature{Args: []Arg{text("X")}, Returns: TypeInteger}, []int{1}, "f(X text) -> integer"},
		{
			Signature{Args: []Arg{text("X"), {Name: "Y", Type: TypeInteger}, opt("Z")}, Returns: TypeText},
			[]int{2, 3},
			"f(X text, Y integer [, Z integer]) -> text",
		},
		{
			Signature{Args: []Arg{text("T"), {Name: "MOD", Type: TypeText, Variadic: true}}, Returns: TypeText},
			[]int{-1},
			"f(T text, MOD text, ...) -> text",
		},
	}
	for _, c := range cases {
		if got := c.sig.NArgs(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: NArgs = %v, want %v", c.str, got, c.want)
		}
		if got := c.sig.String("f"); got != c.str {
			t.Errorf("String = %q, want %q", got, c.str)
		}
	}
}
