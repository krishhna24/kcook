package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func registrations(t *testing.T, root string) []engine.Registration {
	t.Helper()
	ix, err := index.Build(context.Background(), root, index.Options{})
	if err != nil {
		t.Fatalf("index.Build: %v (finish the M1 index tasks first)", err)
	}
	regs, err := Adapter{}.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	return regs
}

func TestRegistrationsFixture(t *testing.T) {
	regs := registrations(t, "../../../testdata/fixtures/minidb")
	got := map[string]engine.Registration{}
	for _, r := range regs {
		got[r.SQLName] = r
	}
	if len(regs) != 5 {
		t.Fatalf("got %d registrations %+v, want 5 (year, length, hash, half, sum)", len(regs), regs)
	}
	if r := got["length"]; r.Primary() != "lengthFunc" || r.NArg != 1 || !r.NArgOK || r.Table != "aBuiltinFunc" || r.Line != 55 {
		t.Errorf("length: %+v", r)
	}
	if r := got["half"]; !reflect.DeepEqual(r.Guards, []string{"MINIDB_ENABLE_MATH_FUNCTIONS"}) {
		t.Errorf("half guards = %q (row sits after an #ifdef inside the initializer list)", r.Guards)
	}
	if r := got["sum"]; r.Macro != "WAGGREGATE" || r.Callbacks["xStep"] != "sumStep" ||
		r.Callbacks["xFinal"] != "sumFinalize" || r.Callbacks["xInverse"] != "" {
		t.Errorf("sum: %+v", r)
	}
	if r := got["year"]; r.Macro != "PURE_DATE" || r.Table != "aDateFuncs" || r.File != "src/date.c" {
		t.Errorf("year: %+v", r)
	}
}

func TestRegistrationsSQLite(t *testing.T) {
	root := os.Getenv("KCOOK_SQLITE_SRC")
	if root == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite source checkout")
	}
	regs := registrations(t, root)
	find := func(name, macro string) (engine.Registration, bool) {
		for _, r := range regs {
			if r.SQLName == name && r.Macro == macro {
				return r, true
			}
		}
		return engine.Registration{}, false
	}
	checks := []struct{ name, macro, file, primary, guard string }{
		{"instr", "FUNCTION", "src/func.c", "instrFunc", ""},
		{"unhex", "FUNCTION", "src/func.c", "unhexFunc", ""},
		{"timediff", "PURE_DATE", "src/date.c", "timediffFunc", ""},
		{"json_array_insert", "JFUNCTION", "src/json.c", "jsonSetFunc", ""},
		{"median", "WAGGREGATE", "src/func.c", "percentStep", "SQLITE_ENABLE_PERCENTILE"},
		{"row_number", "WINDOWFUNCX", "src/window.c", "row_numberStepFunc", ""},
	}
	for _, c := range checks {
		r, ok := find(c.name, c.macro)
		if !ok {
			t.Errorf("%s (%s) not found", c.name, c.macro)
			continue
		}
		if r.File != c.file || r.Primary() != c.primary {
			t.Errorf("%s: file=%s primary=%s, want %s %s", c.name, r.File, r.Primary(), c.file, c.primary)
		}
		if c.guard != "" && !contains(r.Guards, c.guard) {
			t.Errorf("%s: guards %q missing %s", c.name, r.Guards, c.guard)
		}
		t.Logf("%-18s %-11s %s:%d nArg=%s %v guards=%q", r.SQLName, r.Macro, r.File, r.Line, r.NArgRaw, r.Callbacks, r.Guards)
	}
	t.Logf("total registrations: %d", len(regs))
}

func contains(xs []string, x string) bool {
	return slices.Contains(xs, x)
}
