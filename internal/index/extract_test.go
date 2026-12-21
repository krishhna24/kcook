package index

import (
	"reflect"
	"slices"
	"testing"
)

func TestExtractSymbols(t *testing.T) {
	syms, _ := extractFixture(t)

	type want struct {
		file, name string
		kind       SymbolKind
		line       int
		static     bool
		guards     []string
	}
	for _, w := range []want{
		{"src/func.c", "helper", KindFunc, 4, true, nil},
		{"src/util.c", "helper", KindFunc, 6, true, nil},
		{"src/func.c", "lengthFunc", KindFunc, 9, true, nil},
		{"src/func.c", "halfFunc", KindFunc, 26, true, []string{"MINIDB_ENABLE_MATH_FUNCTIONS"}},
		{"src/func.c", "SumCtx", KindTypedef, 32, false, nil},
		{"src/func.c", "SumCtx", KindStruct, 33, false, nil},
		{"src/func.c", "minidbRegisterBuiltinFunctions", KindFunc, 53, false, nil},
		{"src/util.c", "strHash", KindFunc, 10, false, nil},
		{"src/date.c", "yearFunc", KindFunc, 6, true, []string{"!MINIDB_OMIT_DATETIME_FUNCS"}},
		{"src/minidb.h", "strHash", KindProto, 0, false, nil},
		{"src/minidb.h", "sqlite3_value_text", KindProto, 0, false, nil},
		{"src/minidb.h", "FuncDef", KindStruct, 0, false, nil},
		{"src/minidb.h", "WAGGREGATE", KindMacro, 0, false, nil},
	} {
		s, ok := findSymbol(syms, w.file, w.name, w.kind)
		if !ok {
			t.Errorf("missing %s %s in %s", w.kind, w.name, w.file)
			continue
		}
		if w.line != 0 && s.StartLine != w.line {
			t.Errorf("%s:%s StartLine = %d, want %d", w.file, w.name, s.StartLine, w.line)
		}
		if s.Static != w.static {
			t.Errorf("%s:%s Static = %v, want %v", w.file, w.name, s.Static, w.static)
		}
		if !slices.Equal(s.Guards, w.guards) {
			t.Errorf("%s:%s Guards = %q, want %q", w.file, w.name, s.Guards, w.guards)
		}
		if s.ID != NewSymbolID(s.File, s.Kind, s.Name, s.NameOffset) {
			t.Errorf("%s:%s has a non-canonical ID", w.file, w.name)
		}
	}

	if s, _ := findSymbol(syms, "src/func.c", "lengthFunc", KindFunc); s.Signature !=
		"static void lengthFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv)" {
		t.Errorf("lengthFunc Signature = %q", s.Signature)
	}
	if s, _ := findSymbol(syms, "src/minidb.h", "strHash", KindProto); s.Signature !=
		"unsigned int strHash(const char *z)" {
		t.Errorf("strHash proto Signature = %q", s.Signature)
	}

	counts := map[SymbolKind]int{}
	for _, s := range syms {
		if s.File == "src/minidb.h" {
			counts[s.Kind]++
		}
	}
	wantCounts := map[SymbolKind]int{KindProto: 12, KindMacro: 6, KindTypedef: 3, KindStruct: 1}
	if !reflect.DeepEqual(counts, wantCounts) {
		t.Errorf("minidb.h symbol counts = %v, want %v", counts, wantCounts)
	}
}

func TestExtractRefs(t *testing.T) {
	syms, refs := extractFixture(t)
	has := func(file, from, to string, kind RefKind) bool {
		s, ok := findSymbol(syms, file, from, KindFunc)
		if !ok {
			return false
		}
		for _, r := range refs {
			if r.From == s.ID && r.ToName == to && r.Kind == kind {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		file, from, to string
		kind           RefKind
	}{
		{"src/func.c", "hashFunc", "strHash", RefCall},
		{"src/func.c", "hashFunc", "helper", RefCall},
		{"src/func.c", "hashFunc", "SQLITE_NULL", RefIdent},
		{"src/func.c", "sumStep", "SumCtx", RefType},
		{"src/func.c", "minidbRegisterBuiltinFunctions", "FUNCTION", RefCall},
		{"src/func.c", "minidbRegisterBuiltinFunctions", "lengthFunc", RefIdent},
		{"src/func.c", "minidbRegisterBuiltinFunctions", "FuncDef", RefType},
		{"src/util.c", "strHash", "helper", RefCall},
	} {
		if !has(c.file, c.from, c.to, c.kind) {
			t.Errorf("missing %s ref %s -> %s (%s)", c.kind, c.from, c.to, c.file)
		}
	}
	seen := map[[3]string]bool{}
	for _, r := range refs {
		k := [3]string{string(r.From), r.ToName, string(r.Kind)}
		if seen[k] {
			t.Fatalf("duplicate ref %+v (dedupe by From, ToName, Kind)", r)
		}
		seen[k] = true
	}
}
