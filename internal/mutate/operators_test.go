package mutate

import (
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/bench"
)

const snippet = `static void fooFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  const unsigned char *z;
  int i, n;
  assert( argc==1 );
  UNUSED_PARAMETER(argc);
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  z = sqlite3_value_text(argv[0]);
  if( z==0 ) return;
  n = sqlite3_value_bytes(argv[0]);
  for(i=0; i<n; i++){
    if( z[i]>=0x80 ) break;
  }
  if( sqlite3_value_type(argv[0])!=SQLITE_NULL ){
    sqlite3_result_int64(ctx, i);
  }
  sqlite3_result_text(ctx, (char*)z, n, SQLITE_TRANSIENT);
  sqlite3_result_double(ctx, n>0 ? 1.5 : 0.5);
  return;
}
`

func genSnippet(t *testing.T) []Mutant {
	t.Helper()
	task := bench.Task{ID: "t-foo", SQLName: "foo", Mask: &bench.MaskSpec{File: "src/x.c", Callbacks: []string{"fooFunc"}}}
	ms, err := Generate(task, []byte(snippet))
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func TestGenerateOperators(t *testing.T) {
	ms := genSnippet(t)
	got := map[string]bool{}
	for _, m := range ms {
		got[string(m.Operator)+" "+m.Original+" => "+m.Mutated] = true
		if strings.Contains(m.Original, "assert") || strings.Contains(m.Original, "UNUSED_PARAMETER") {
			t.Errorf("mutated a no-op macro: %s %q", m.ID, m.Original)
		}
		if m.Line == 4 {
			t.Errorf("mutated inside assert(): %s", m.ID)
		}
	}
	want := []string{
		"ROR < => <=",
		"ROR >= => >",
		"OBO 0x80 => 0x81",
		"OBO 0x80 => 0x7f",
		"OBO 0 => (-1)",
		"OBO i => i+1",
		"NCD   if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;\n => ",
		"NCD   if( z==0 ) return;\n => ",
		"DST SQLITE_TRANSIENT => SQLITE_STATIC",
		"RTS sqlite3_result_int64 => sqlite3_result_double",
		"RTS sqlite3_result_double => sqlite3_result_int64",
		"NEG z[i]>=0x80 => !(z[i]>=0x80)",
		"NEG i<n => !(i<n)",
		"NEG n>0 => !(n>0)",
		"SDL break; => ;",
		"SDL   n = sqlite3_value_bytes(argv[0]);\n => ",
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing mutant %q", w)
		}
	}
	found := false
	for _, m := range ms {
		if m.Operator == NCD && strings.HasPrefix(m.Mutated, "{") && strings.Contains(m.Mutated, "sqlite3_result_int64") {
			found = true
		}
		if m.Operator == SDL && m.Line == 18 {
			t.Errorf("deleted the trailing return: %s", m.ID)
		}
	}
	if !found {
		t.Error("no NCD mutant for the != SQLITE_NULL wrapper")
	}
}

func TestDiffRoundTrip(t *testing.T) {
	src := []byte(snippet)
	for _, m := range genSnippet(t) {
		d := m.Diff(src)
		got, err := applyUnified(src, d)
		if err != nil {
			t.Fatalf("%s: %v\n%s", m.ID, err, d)
		}
		if string(got) != string(m.Apply(src)) {
			t.Fatalf("%s: diff does not reproduce the mutant\n%s", m.ID, d)
		}
	}
}

func TestIDsUniqueAndSelectDeterministic(t *testing.T) {
	ms := genSnippet(t)
	ids := map[string]bool{}
	for _, m := range ms {
		if ids[m.ID] {
			t.Errorf("duplicate id %s", m.ID)
		}
		ids[m.ID] = true
	}
	a, b := Select(ms, 1), Select(ms, 1)
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("select: %d vs %d", len(a), len(b))
	}
	per := map[Operator]int{}
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatal("Select is not deterministic")
		}
		per[a[i].Operator]++
	}
	for op, n := range per {
		if n != 1 {
			t.Errorf("%s: %d mutants after cap 1", op, n)
		}
	}
}
