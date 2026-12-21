package index

import "testing"

func TestResolveFixture(t *testing.T) {
	syms, refs := extractFixture(t)
	edges, unresolved := Resolve(syms, refs)

	id := func(file, name string, kind SymbolKind) SymbolID {
		s, ok := findSymbol(syms, file, name, kind)
		if !ok {
			t.Fatalf("fixture symbol %s %s missing (fix Extract first)", file, name)
		}
		return s.ID
	}
	hasEdge := func(from, to SymbolID, kind RefKind) bool {
		for _, e := range edges {
			if e.From == from && e.To == to && e.Kind == kind {
				return true
			}
		}
		return false
	}
	hash := id("src/func.c", "hashFunc", KindFunc)
	reg := id("src/func.c", "minidbRegisterBuiltinFunctions", KindFunc)
	for _, c := range []struct {
		name     string
		from, to SymbolID
		kind     RefKind
	}{
		{"static helper resolves within func.c", hash, id("src/func.c", "helper", KindFunc), RefCall},
		{"static helper resolves within util.c", id("src/util.c", "strHash", KindFunc), id("src/util.c", "helper", KindFunc), RefCall},
		{"definition beats prototype", hash, id("src/util.c", "strHash", KindFunc), RefCall},
		{"API call falls back to prototype", hash, id("src/minidb.h", "sqlite3_value_text", KindProto), RefCall},
		{"macro identifier becomes RefMacro", hash, id("src/minidb.h", "SQLITE_NULL", KindMacro), RefMacro},
		{"registration macro call becomes RefMacro", reg, id("src/minidb.h", "FUNCTION", KindMacro), RefMacro},
		{"function pointer in FuncDef table", reg, id("src/func.c", "lengthFunc", KindFunc), RefIdent},
		{"type ref resolves to the typedef (tie with struct broken by line)", id("src/func.c", "sumStep", KindFunc), id("src/func.c", "SumCtx", KindTypedef), RefType},
	} {
		if !hasEdge(c.from, c.to, c.kind) {
			t.Errorf("%s: edge missing", c.name)
		}
	}
	for _, e := range edges {
		if e.From == hash && e.To == id("src/util.c", "helper", KindFunc) {
			t.Errorf("hashFunc must not see util.c's static helper")
		}
	}
	foundArgv := false
	for _, r := range unresolved {
		foundArgv = foundArgv || r.ToName == "argv"
	}
	if !foundArgv {
		t.Errorf("locals like argv should be reported as unresolved")
	}
}
