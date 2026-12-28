package plan

import (
	"encoding/json"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

const (
	hdr  = "src/sqliteInt.h"
	date = "src/date.c"
	fn   = "src/func.c"
	ext  = "ext/misc/datetool.c"
)

func sym(file string, kind index.SymbolKind, name string, line int, static bool) index.Symbol {
	return index.Symbol{ID: index.NewSymbolID(file, kind, name, line*100), Name: name, Kind: kind, File: file, StartLine: line, EndLine: line, Static: static}
}

func testIndex() (*index.Index, []engine.Registration) {
	files := []index.File{{Path: hdr}, {Path: date}, {Path: fn}, {Path: ext}}
	syms := []index.Symbol{
		sym(hdr, index.KindTypedef, "i64", 5, false),
		sym(hdr, index.KindTypedef, "sqlite3_context", 6, false),
		sym(hdr, index.KindTypedef, "sqlite3_value", 7, false),
		sym(hdr, index.KindProto, "sqlite3_result_text", 10, false),
		sym(hdr, index.KindProto, "sqlite3_result_null", 11, false),
		sym(hdr, index.KindProto, "sqlite3_value_text", 12, false),
		sym(hdr, index.KindMacro, "PURE_DATE", 20, false),
		sym(hdr, index.KindMacro, "FUNCTION", 21, false),
		sym(hdr, index.KindMacro, "SQLITE_TRANSIENT", 22, false),
		sym(date, index.KindTypedef, "DateTime", 30, false),
		sym(date, index.KindFunc, "isDate", 40, true),
		sym(date, index.KindFunc, "computeYMD", 50, true),
		sym(date, index.KindFunc, "computeJD", 60, true),
		sym(date, index.KindFunc, "dateFunc", 70, true),
		sym(date, index.KindGlobal, "aDateTimeFuncs", 80, true),
		sym(fn, index.KindFunc, "instrFunc", 100, true),
		sym(fn, index.KindGlobal, "aBuiltinFunc", 200, true),
		sym(ext, index.KindFunc, "isDate", 10, true),
	}
	ix := index.NewFromParts("/repo", files, syms, nil, nil)
	regs := []engine.Registration{
		{SQLName: "date", Macro: "PURE_DATE", Table: "aDateTimeFuncs", File: date, Line: 81, Callbacks: map[string]string{"xFunc": "dateFunc"}, Args: []string{"date", "-1", "0", "0", "dateFunc"}},
		{SQLName: "instr", Macro: "FUNCTION", Table: "aBuiltinFunc", File: fn, Line: 201, Callbacks: map[string]string{"xFunc": "instrFunc"}},
	}
	return ix, regs
}

func testRequest() characterize.Request {
	sig := characterize.Signature{
		Args:    []characterize.Arg{{Name: "time_value", Type: characterize.TypeText}, {Name: "modifier", Type: characterize.TypeText, Variadic: true}},
		Returns: characterize.TypeText,
	}
	return characterize.Request{
		Name: "yearweek", Engine: "sqlite", Category: characterize.Scalar, Signature: sig, NArgs: sig.NArgs(),
		Description: "Return the ISO 8601 week-numbering year and week of the date, as 'YYYY-WW'.",
		Examples:    []characterize.Example{{SQL: "SELECT yearweek('2026-12-27');", Expected: "2026-52"}, {SQL: "SELECT yearweek(NULL);", Null: true}},
		Hints:       characterize.Hints{Macro: "PURE_DATE", Table: "aDateTimeFuncs"},
	}
}

func testBundle() characterize.ContextBundle {
	ix, _ := testIndex()
	item := func(name, decl string) characterize.ContextItem {
		s := ix.Lookup(name)[0]
		return characterize.ContextItem{Symbol: s, Dist: 1, UsedBy: []string{"date"}, Decl: decl}
	}
	return characterize.ContextBundle{
		Items: []characterize.ContextItem{
			item("isDate", "static int isDate(sqlite3_context *context, int argc, sqlite3_value **argv, DateTime *p);"),
			item("computeYMD", "static void computeYMD(DateTime *p);"),
		},
		TargetFiles: []characterize.TargetFile{{Path: date, Tables: []string{"aDateTimeFuncs"}, Score: 5}},
		Guards:      characterize.Guards{Registration: []string{"!SQLITE_OMIT_DATETIME_FUNCS"}},
	}
}

func testRelated() []characterize.RelatedFunction {
	_, regs := testIndex()
	return []characterize.RelatedFunction{{SQLName: "date", Registration: regs[0], Category: characterize.Scalar, Score: 5}}
}

func reg(table, line string) *Registration { return &Registration{Table: table, Line: line} }

func goodPlan() Plan {
	return Plan{Strategy: ReuseSibling, Summary: "Follow dateFunc.", Units: []Unit{{
		File: date, Symbol: "yearweekFunc", Kind: KindNew,
		Signature:         "static void yearweekFunc(sqlite3_context *context, int argc, sqlite3_value **argv)",
		Description:       "Parse the date with isDate, compute the ISO week, return text.",
		Steps:             []string{"isDate into a DateTime", "computeYMD", "format and return"},
		ReferencedSymbols: []string{"isDate", "computeYMD()", "struct DateTime", "sqlite3_result_text", "SQLITE_TRANSIENT", "memcpy", "int"},
		Guards:            []string{"!SQLITE_OMIT_DATETIME_FUNCS"},
		Registration:      reg("aDateTimeFuncs", "PURE_DATE(yearweek, -1, 0, 0, yearweekFunc),"),
	}}}
}

func helperPlan() Plan {
	p := goodPlan()
	p.Strategy = NewHelperScratch
	p.Summary = "Put the ISO-week arithmetic in a helper."
	helper := Unit{
		File: date, Symbol: "isoWeek", Kind: KindNew, Signature: "static void isoWeek(DateTime *p, int *pY, int *pW)",
		Description: "ISO year and week of p.", Steps: []string{"computeJD", "weekday arithmetic"},
		ReferencedSymbols: []string{"computeJD", "DateTime"}, Guards: []string{},
	}
	p.Units[0].ReferencedSymbols = []string{"isDate", "isoWeek", "sqlite3_result_text"}
	p.Units = append([]Unit{helper}, p.Units...)
	return p
}

func badPlan() Plan {
	return Plan{Strategy: ReuseScratch, Summary: "Put it next to instr.", Units: []Unit{
		{
			File: fn, Symbol: "yearweekFunc", Kind: KindNew, Description: "callback", Steps: []string{},
			ReferencedSymbols: []string{"isDate", "madeUpHelper"}, Guards: []string{},
			Registration: reg("aDateTimeFuncs", "PURE_DATE(yearweek, -1, 0, 0, yearweekFunc),"),
		},
		{
			File: "../outside.c", Symbol: "weekHelper", Kind: KindNew, Description: "helper", Steps: []string{},
			ReferencedSymbols: []string{}, Guards: []string{},
		},
	}}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func wire(p Plan) string {
	return mustJSON(body{Strategy: p.Strategy, Summary: p.Summary, Units: p.Units})
}
