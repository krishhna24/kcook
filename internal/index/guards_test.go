package index

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestScanGuardsSynthetic(t *testing.T) {
	src := `int a;
#ifdef A
int b;
#  if  defined(B)   &&  C  /* why */
int c;
# elif D
int d;
# else
int e;
#  endif
#ifndef E
int f;
#else
int g;
#endif
#endif
#if X && \
    Y
int h;
#endif
#endif
int i;
`
	g := ScanGuards([]byte(src))
	if len(g) != 22 {
		t.Fatalf("len(GuardMap) = %d, want 22 (one entry per line)", len(g))
	}
	want := map[int][]string{
		1:  nil,
		3:  {"A"},
		5:  {"A", "defined(B) && C"},
		7:  {"A", "D"},
		9:  {"A", "!D"},
		12: {"A", "!E"},
		14: {"A", "E"},
		19: {"X && Y"},
		22: nil,
	}
	for line, w := range want {
		if got := g.At(line); !slices.Equal(got, w) {
			t.Errorf("line %d: guards = %q, want %q", line, got, w)
		}
	}
}

func TestScanGuardsFixture(t *testing.T) {
	read := func(rel string) GuardMap {
		src, err := os.ReadFile(filepath.Join(fixtureRoot, rel))
		if err != nil {
			t.Fatal(err)
		}
		return ScanGuards(src)
	}
	fn := read("src/func.c")
	if got := fn.At(26); !reflect.DeepEqual(got, []string{"MINIDB_ENABLE_MATH_FUNCTIONS"}) {
		t.Errorf("func.c:26 (halfFunc) guards = %q", got)
	}
	if got := fn.At(58); !reflect.DeepEqual(got, []string{"MINIDB_ENABLE_MATH_FUNCTIONS"}) {
		t.Errorf("func.c:58 (half registration, inside an initializer list) guards = %q", got)
	}
	if got := fn.At(55); len(got) != 0 {
		t.Errorf("func.c:55 should be unguarded, got %q", got)
	}
	date := read("src/date.c")
	if got := date.At(16); !reflect.DeepEqual(got, []string{"!MINIDB_OMIT_DATETIME_FUNCS"}) {
		t.Errorf("date.c:16 guards = %q", got)
	}
	hdr := read("src/minidb.h")
	for line := 1; line <= len(hdr); line++ {
		for _, gd := range hdr.At(line) {
			if gd == "!MINIDB_H" || gd == "MINIDB_H" {
				t.Fatalf("minidb.h:%d: include guard leaked into stack %q", line, hdr.At(line))
			}
		}
	}
}

func TestScanGuardsEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want []string
	}{
		{"no trailing newline", "#ifdef A\nint x;", 2, []string{"A"}},
		{"else of compound", "#if A && B\n#else\nint x;\n#endif\n", 3, []string{"!(A && B)"}},
		{"line comment stripped", "#if A // note\nint x;\n#endif\n", 2, []string{"A"}},
		{"guard not at end is kept", "#ifndef H\n#define H\n#endif\nint x;\n#ifdef Z\n#endif\n", 4, nil},
		{"guard closing early: inner still works", "#ifndef H\n#define H\n#endif\n#ifdef Z\nint z;\n#endif\n", 5, []string{"Z"}},
		{"stray else and elif", "#else\n#elif Q\nint x;\n", 3, nil},
		{"unterminated if", "#ifdef A\nint x;\n", 2, []string{"A"}},
		{"CRLF", "#ifdef A\r\nint x;\r\n#endif\r\n", 2, []string{"A"}},
	}
	for _, c := range cases {
		g := ScanGuards([]byte(c.src))
		if got := g.At(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: line %d = %q, want %q", c.name, c.line, got, c.want)
		}
	}
	if g := ScanGuards(nil); len(g) != 0 {
		t.Errorf("empty input: len = %d", len(g))
	}
}

func TestScanGuardsLineCount(t *testing.T) {
	for _, s := range []string{"", "a", "a\n", "a\nb", "#if X \\\n Y\n#endif"} {
		if got, want := len(ScanGuards([]byte(s))), countLines([]byte(s)); got != want {
			t.Errorf("%q: len = %d, want %d", s, got, want)
		}
	}
}
