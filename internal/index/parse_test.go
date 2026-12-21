package index

import (
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestParseCountsErrors(t *testing.T) {
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		src     string
		atLeast int
		exact   bool
	}{
		{"int add(int a, int b){ return a+b; }\n", 0, true},
		{"int f( { return 1 }\n", 1, false},
	} {
		pf, err := p.Parse(File{Path: "t.c"}, []byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		got := pf.ErrorCount
		pf.Close()
		if (c.exact && got != c.atLeast) || got < c.atLeast {
			t.Errorf("%q: ErrorCount = %d, want %s%d", c.src, got, map[bool]string{true: "", false: ">= "}[c.exact], c.atLeast)
		}
	}
}

func countErrorsRecursive(n *sitter.Node) int {
	count := 0
	if n.IsError() || n.IsMissing() {
		count++
	}
	for i := range n.ChildCount() {
		count += countErrorsRecursive(n.Child(i))
	}
	return count
}

func TestParseErrorCountMatchesRecursive(t *testing.T) {
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	srcs := []string{
		"",
		"int x;\n",
		"int f( { return 1 }\n",
		"int f(void) { return 1 }\n",
		"struct { int a; ; ; } x = { 1, , 2 };\nint g(){ if ( }\n",
		"#if X\nstatic const T a[] = {\n#ifdef Y\n F(a),\n#endif\n};\n#endif\n",
	}
	for _, s := range srcs {
		pf, err := p.Parse(File{Path: "t.c"}, []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		want := countErrorsRecursive(pf.Tree.RootNode())
		if pf.ErrorCount != want {
			t.Errorf("%q: cursor count = %d, recursive count = %d", s, pf.ErrorCount, want)
		}
		if root := pf.Tree.RootNode(); root.ChildCount() > 0 {
			if sub := countErrors(root.Child(0)); sub > pf.ErrorCount {
				t.Errorf("%q: subtree count %d > total %d", s, sub, pf.ErrorCount)
			}
		}
		pf.Close()
	}
	if countErrors(nil) != 0 {
		t.Error("countErrors(nil) != 0")
	}
}
