package characterize

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

const charRoot = "../../testdata/fixtures/characterize"

const (
	hdr  = "src/sqliteInt.h"
	date = "src/date.c"
	fn   = "src/func.c"
	util = "src/util.c"
	ext  = "ext/misc/datetool.c"
)

var dtGuard = []string{"!SQLITE_OMIT_DATETIME_FUNCS"}

type symSpec struct {
	file   string
	kind   index.SymbolKind
	name   string
	start  int
	end    int
	static bool
	sig    string
	guards []string
}

const (
	sigCallback = "(sqlite3_context *context, int argc, sqlite3_value **argv)"
)

var fixtureSyms = []symSpec{
	{hdr, index.KindTypedef, "i64", 5, 5, false, "", nil},
	{hdr, index.KindTypedef, "sqlite3_context", 6, 6, false, "", nil},
	{hdr, index.KindTypedef, "sqlite3_value", 7, 7, false, "", nil},
	{hdr, index.KindTypedef, "FuncDef", 8, 8, false, "", nil},
	{hdr, index.KindStruct, "FuncDef", 9, 13, false, "", nil},
	{hdr, index.KindMacro, "SQLITEINT_H", 3, 3, false, "", nil},
	{hdr, index.KindMacro, "SQLITE_NULL", 15, 15, false, "", nil},
	{hdr, index.KindMacro, "SQLITE_BLOB", 16, 16, false, "", nil},
	{hdr, index.KindMacro, "SQLITE_TRANSIENT", 17, 17, false, "", nil},
	{hdr, index.KindMacro, "UNUSED_PARAMETER", 18, 18, false, "", nil},
	{hdr, index.KindMacro, "FUNCTION", 20, 20, false, "", nil},
	{hdr, index.KindMacro, "PURE_DATE", 21, 21, false, "", nil},
	{hdr, index.KindMacro, "DFUNCTION", 22, 22, false, "", nil},
	{hdr, index.KindMacro, "WAGGREGATE", 23, 23, false, "", nil},
	{hdr, index.KindProto, "sqlite3_value_type", 25, 25, false, "int sqlite3_value_type(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_bytes", 26, 26, false, "int sqlite3_value_bytes(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_int", 27, 27, false, "int sqlite3_value_int(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_double", 28, 28, false, "double sqlite3_value_double(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_text", 29, 29, false, "const unsigned char *sqlite3_value_text(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_blob", 30, 30, false, "const void *sqlite3_value_blob(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_dup", 31, 31, false, "sqlite3_value *sqlite3_value_dup(const sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_value_free", 32, 32, false, "void sqlite3_value_free(sqlite3_value*)", nil},
	{hdr, index.KindProto, "sqlite3_result_int", 33, 33, false, "void sqlite3_result_int(sqlite3_context*, int)", nil},
	{hdr, index.KindProto, "sqlite3_result_double", 34, 34, false, "void sqlite3_result_double(sqlite3_context*, double)", nil},
	{hdr, index.KindProto, "sqlite3_result_text", 35, 35, false, "void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*))", nil},
	{hdr, index.KindProto, "sqlite3_result_error_nomem", 36, 36, false, "void sqlite3_result_error_nomem(sqlite3_context*)", nil},
	{hdr, index.KindProto, "sqlite3_aggregate_context", 37, 37, false, "void *sqlite3_aggregate_context(sqlite3_context*, int)", nil},
	{hdr, index.KindProto, "sqlite3Utf8CharLen", 38, 38, false, "int sqlite3Utf8CharLen(const char *z, int nByte)", nil},
	{hdr, index.KindProto, "sqlite3InsertBuiltinFuncs", 39, 39, false, "void sqlite3InsertBuiltinFuncs(FuncDef *aDef, int nDef)", nil},

	{date, index.KindTypedef, "DateTime", 5, 5, false, "", dtGuard},
	{date, index.KindStruct, "DateTime", 6, 11, false, "", dtGuard},
	{date, index.KindFunc, "parseYyyyMmDd", 13, 17, true, "static int parseYyyyMmDd(const char *zDate, DateTime *p)", dtGuard},
	{date, index.KindFunc, "parseDateOrTime", 19, 22, true, "static int parseDateOrTime(const char *zDate, DateTime *p)", dtGuard},
	{date, index.KindFunc, "computeJD", 24, 28, true, "static void computeJD(DateTime *p)", dtGuard},
	{date, index.KindFunc, "computeYMD", 30, 34, true, "static void computeYMD(DateTime *p)", dtGuard},
	{date, index.KindFunc, "isDate", 37, 49, true, "static int isDate(sqlite3_context *context, int argc, sqlite3_value **argv, DateTime *p)", dtGuard},
	{date, index.KindFunc, "juliandayFunc", 52, 62, true, "static void juliandayFunc" + sigCallback, dtGuard},
	{date, index.KindFunc, "dateFunc", 65, 80, true, "static void dateFunc" + sigCallback, dtGuard},
	{date, index.KindFunc, "timediffFunc", 83, 98, true, "static void timediffFunc(sqlite3_context *context, int NotUsed1, sqlite3_value **argv)", dtGuard},
	{date, index.KindFunc, "cdateFunc", 101, 109, true, "static void cdateFunc(sqlite3_context *context, int NotUsed, sqlite3_value **NotUsed2)", dtGuard},
	{date, index.KindFunc, "sqlite3RegisterDateTimeFunctions", 112, 122, false, "void sqlite3RegisterDateTimeFunctions(void)", nil},

	{fn, index.KindFunc, "lengthFunc", 6, 14, true, "static void lengthFunc" + sigCallback, nil},
	{fn, index.KindFunc, "instrFunc", 17, 56, true, "static void instrFunc" + sigCallback, nil},
	{fn, index.KindFunc, "printfFunc", 59, 69, true, "static void printfFunc" + sigCallback, nil},
	{fn, index.KindFunc, "hexFunc", 72, 90, true, "static void hexFunc" + sigCallback, nil},
	{fn, index.KindFunc, "substrFunc", 93, 112, true, "static void substrFunc" + sigCallback, nil},
	{fn, index.KindFunc, "nullifFunc", 115, 124, true, "static void nullifFunc(sqlite3_context *context, int NotUsed, sqlite3_value **argv)", nil},
	{fn, index.KindTypedef, "SumCtx", 126, 126, false, "", nil},
	{fn, index.KindStruct, "SumCtx", 127, 130, false, "", nil},
	{fn, index.KindFunc, "sumStep", 132, 140, true, "static void sumStep" + sigCallback, nil},
	{fn, index.KindFunc, "sumFinalize", 142, 145, true, "static void sumFinalize(sqlite3_context *context)", nil},
	{fn, index.KindFunc, "sqlite3RegisterBuiltinFunctions", 147, 160, false, "void sqlite3RegisterBuiltinFunctions(void)", nil},

	{util, index.KindFunc, "sqlite3Utf8CharLen", 4, 9, false, "int sqlite3Utf8CharLen(const char *zIn, int nByte)", nil},
	{util, index.KindFunc, "sqlite3InsertBuiltinFuncs", 11, 14, false, "void sqlite3InsertBuiltinFuncs(FuncDef *aDef, int nDef)", nil},

	{ext, index.KindTypedef, "i64", 5, 5, false, "", nil},
	{ext, index.KindGlobal, "N", 6, 6, false, "", nil},
	{ext, index.KindGlobal, "Y", 7, 7, false, "", nil},
	{ext, index.KindFunc, "isDate", 9, 11, true, "static int isDate(const char *z)", nil},
	{ext, index.KindFunc, "dateFunc", 13, 17, true, "static void dateFunc" + sigCallback, nil},
}

var fixtureUses = map[string][]string{
	date + ":parseYyyyMmDd":   {date + ":DateTime"},
	date + ":parseDateOrTime": {date + ":parseYyyyMmDd", date + ":DateTime"},
	date + ":computeJD":       {date + ":DateTime", ext + ":i64"},
	date + ":computeYMD":      {date + ":DateTime"},
	date + ":isDate": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", date + ":DateTime",
		hdr + ":sqlite3_value_type", hdr + ":SQLITE_NULL", hdr + ":sqlite3_value_text", date + ":parseDateOrTime",
	},
	date + ":juliandayFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", date + ":DateTime",
		date + ":isDate", date + ":computeJD", hdr + ":sqlite3_result_double",
	},
	date + ":dateFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", date + ":DateTime",
		date + ":isDate", date + ":computeYMD", ext + ":Y",
		hdr + ":sqlite3_result_text", hdr + ":SQLITE_TRANSIENT",
	},
	date + ":timediffFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", date + ":DateTime",
		hdr + ":UNUSED_PARAMETER", date + ":isDate", date + ":computeYMD", hdr + ":sqlite3_result_text", hdr + ":SQLITE_TRANSIENT",
	},
	date + ":cdateFunc":                        {hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER", date + ":dateFunc"},
	date + ":sqlite3RegisterDateTimeFunctions": {hdr + ":FuncDef", hdr + ":PURE_DATE", hdr + ":DFUNCTION", hdr + ":sqlite3InsertBuiltinFuncs"},

	fn + ":lengthFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER",
		hdr + ":sqlite3_value_type", hdr + ":SQLITE_NULL", hdr + ":sqlite3_result_int", hdr + ":sqlite3_value_bytes",
	},
	fn + ":instrFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER",
		hdr + ":sqlite3_value_type", hdr + ":SQLITE_NULL", hdr + ":sqlite3_value_bytes", hdr + ":SQLITE_BLOB",
		hdr + ":sqlite3_value_blob", hdr + ":sqlite3_value_dup", hdr + ":sqlite3_value_text", hdr + ":sqlite3_result_int",
		hdr + ":sqlite3_value_free", hdr + ":sqlite3_result_error_nomem",
		ext + ":N",
	},
	fn + ":printfFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":sqlite3_value_text",
		hdr + ":sqlite3_result_text", hdr + ":SQLITE_TRANSIENT",
	},
	fn + ":hexFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER",
		hdr + ":sqlite3_value_blob", hdr + ":sqlite3_value_bytes", hdr + ":sqlite3_result_error_nomem",
		hdr + ":sqlite3_result_text", hdr + ":SQLITE_TRANSIENT",
	},
	fn + ":substrFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":sqlite3_value_type",
		hdr + ":SQLITE_NULL", hdr + ":sqlite3_value_int", hdr + ":SQLITE_BLOB", hdr + ":sqlite3_value_blob",
		hdr + ":sqlite3_value_bytes", hdr + ":sqlite3_value_text", util + ":sqlite3Utf8CharLen",
		hdr + ":sqlite3_result_text", hdr + ":SQLITE_TRANSIENT",
	},
	fn + ":nullifFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER",
		hdr + ":sqlite3_value_type", hdr + ":sqlite3_result_int", hdr + ":sqlite3_value_int",
	},
	fn + ":sumStep": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", fn + ":SumCtx", hdr + ":UNUSED_PARAMETER",
		hdr + ":sqlite3_aggregate_context", hdr + ":sqlite3_value_type", hdr + ":SQLITE_NULL", hdr + ":sqlite3_value_double",
	},
	fn + ":sumFinalize":                     {hdr + ":sqlite3_context", fn + ":SumCtx", hdr + ":sqlite3_aggregate_context", hdr + ":sqlite3_result_double"},
	fn + ":sqlite3RegisterBuiltinFunctions": {hdr + ":FuncDef", hdr + ":FUNCTION", hdr + ":WAGGREGATE", hdr + ":sqlite3InsertBuiltinFuncs"},

	util + ":sqlite3InsertBuiltinFuncs": {hdr + ":FuncDef", hdr + ":UNUSED_PARAMETER"},

	ext + ":dateFunc": {
		hdr + ":sqlite3_context", hdr + ":sqlite3_value", hdr + ":UNUSED_PARAMETER",
		ext + ":isDate", hdr + ":sqlite3_value_text", ext + ":N",
	},
}

var fixtureIdents = map[string][]string{
	date + ":sqlite3RegisterDateTimeFunctions": {date + ":juliandayFunc", date + ":dateFunc", date + ":timediffFunc", date + ":cdateFunc"},
	fn + ":sqlite3RegisterBuiltinFunctions": {
		fn + ":lengthFunc", fn + ":instrFunc", fn + ":printfFunc", fn + ":hexFunc",
		fn + ":substrFunc", fn + ":nullifFunc", fn + ":sumStep", fn + ":sumFinalize",
	},
}

func reg(file, table, macro, name string, nArg, line int, guards []string, cbs map[string]string) engine.Registration {
	return engine.Registration{
		SQLName: name, Macro: macro, Table: table, File: file, Line: line,
		NArg: nArg, NArgRaw: strconv.Itoa(nArg), NArgOK: true, Callbacks: cbs, Guards: guards,
	}
}

var fixtureRegs = []engine.Registration{
	reg(date, "aDateTimeFuncs", "PURE_DATE", "julianday", -1, 115, dtGuard, map[string]string{"xFunc": "juliandayFunc"}),
	reg(date, "aDateTimeFuncs", "PURE_DATE", "date", -1, 116, dtGuard, map[string]string{"xFunc": "dateFunc"}),
	reg(date, "aDateTimeFuncs", "PURE_DATE", "timediff", 2, 117, dtGuard, map[string]string{"xFunc": "timediffFunc"}),
	reg(date, "aDateTimeFuncs", "DFUNCTION", "current_date", 0, 118, dtGuard, map[string]string{"xFunc": "cdateFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "length", 1, 149, nil, map[string]string{"xFunc": "lengthFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "instr", 2, 150, nil, map[string]string{"xFunc": "instrFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "printf", -1, 151, nil, map[string]string{"xFunc": "printfFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "hex", 1, 152, nil, map[string]string{"xFunc": "hexFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "substr", 2, 153, nil, map[string]string{"xFunc": "substrFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "substr", 3, 154, nil, map[string]string{"xFunc": "substrFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "substring", 2, 155, nil, map[string]string{"xFunc": "substrFunc"}),
	reg(fn, "aBuiltinFunc", "FUNCTION", "nullif", 2, 156, nil, map[string]string{"xFunc": "nullifFunc"}),
	reg(fn, "aBuiltinFunc", "WAGGREGATE", "sum", 1, 157, nil,
		map[string]string{"xStep": "sumStep", "xFinal": "sumFinalize", "xValue": "sumFinalize"}),
}

type fixture struct {
	ix   *index.Index
	regs []engine.Registration
	src  *DirSource
	ids  map[string]index.SymbolID
}

func (f *fixture) id(t *testing.T, key string) index.SymbolID {
	t.Helper()
	id, ok := f.ids[key]
	if !ok {
		t.Fatalf("fixture has no symbol %q", key)
	}
	return id
}

func (f *fixture) sym(t *testing.T, key string) index.Symbol {
	t.Helper()
	s, _ := f.ix.Symbol(f.id(t, key))
	return s
}

func (f *fixture) key(id index.SymbolID) string {
	if s, ok := f.ix.Symbol(id); ok {
		return s.File + ":" + s.Name
	}
	return string(id)
}

func (f *fixture) keys(ids []index.SymbolID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = f.key(id)
	}
	sort.Strings(out)
	return out
}

func refKindFor(k index.SymbolKind) index.RefKind {
	switch k {
	case index.KindMacro:
		return index.RefMacro
	case index.KindTypedef, index.KindStruct:
		return index.RefType
	case index.KindGlobal:
		return index.RefIdent
	default:
		return index.RefCall
	}
}

func loadFixture(t *testing.T) *fixture {
	t.Helper()
	src := NewDirSource(charRoot)
	f := &fixture{src: src, ids: map[string]index.SymbolID{}}
	var syms []index.Symbol
	files := map[string]bool{}
	for _, s := range fixtureSyms {
		off := nameOffset(t, s)
		sym := index.Symbol{
			ID: index.NewSymbolID(s.file, s.kind, s.name, off), Name: s.name, Kind: s.kind,
			File: s.file, StartLine: s.start, EndLine: s.end, NameOffset: off, Static: s.static,
			Signature: s.sig, Guards: s.guards,
		}
		syms = append(syms, sym)
		if _, dup := f.ids[s.file+":"+s.name]; !dup {
			f.ids[s.file+":"+s.name] = sym.ID
		}
		files[s.file] = true
	}
	sort.SliceStable(syms, func(i, j int) bool {
		a, b := syms[i], syms[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.Kind < b.Kind
	})
	byID := map[index.SymbolID]index.Symbol{}
	for _, s := range syms {
		byID[s.ID] = s
	}
	var edges []index.Edge
	add := func(from string, tos []string, kind func(index.Symbol) index.RefKind) {
		fid := f.id(t, from)
		for _, to := range tos {
			tid := f.id(t, to)
			edges = append(edges, index.Edge{From: fid, To: tid, Kind: kind(byID[tid])})
		}
	}
	for _, from := range sortedKeys(fixtureUses) {
		add(from, fixtureUses[from], func(s index.Symbol) index.RefKind { return refKindFor(s.Kind) })
	}
	for _, from := range sortedKeys(fixtureIdents) {
		add(from, fixtureIdents[from], func(index.Symbol) index.RefKind { return index.RefIdent })
	}
	var fl []index.File
	for _, p := range sortedKeys(files) {
		fl = append(fl, index.File{Path: p, Lang: index.LangC})
	}
	f.ix = index.NewFromParts(charRoot, fl, syms, edges, map[string]int{})
	f.regs = append([]engine.Registration(nil), fixtureRegs...)
	return f
}

func nameOffset(t *testing.T, s symSpec) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(charRoot, s.file))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	if s.start < 1 || s.start > len(lines) {
		t.Fatalf("%s:%s: line %d out of range", s.file, s.name, s.start)
	}
	off := 0
	for _, l := range lines[:s.start-1] {
		off += len(l)
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(s.name) + `\b`)
	locs := re.FindAllStringIndex(lines[s.start-1], -1)
	if len(locs) == 0 {
		t.Fatalf("%s:%d does not contain %s (fixture line numbers are stale)", s.file, s.start, s.name)
	}
	if s.kind == index.KindTypedef {
		return off + locs[len(locs)-1][0]
	}
	return off + locs[0][0]
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func loadTaskReq(t *testing.T, name string) Request {
	t.Helper()
	task, err := LoadTask(filepath.Join("../../testdata/tasks", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return task.Request()
}
