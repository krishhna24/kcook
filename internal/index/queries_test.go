package index

import (
	"slices"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

const funcDefQuery = `
(function_definition
  declarator: [
    (function_declarator declarator: (identifier) @name)
    (pointer_declarator declarator: (function_declarator declarator: (identifier) @name))
  ]) @def
`

func TestFuncDefQueryExample(t *testing.T) {
	q, qerr := sitter.NewQuery(cLanguage, funcDefQuery)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer q.Close()
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	pf, err := p.Parse(File{Path: "q.c"}, []byte("int a(void){return 0;}\nchar *b(int x){return 0;}\nint c(void);\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	var names []string
	matches := qc.Matches(q, pf.Tree.RootNode(), pf.Src)
	for m := matches.Next(); m != nil; m = matches.Next() {
		for _, c := range m.Captures {
			if q.CaptureNames()[c.Index] == "name" {
				names = append(names, pf.Text(&c.Node))
			}
		}
	}
	if !slices.Equal(names, []string{"a", "b"}) {
		t.Errorf("funcDefQuery names = %v, want [a b]", names)
	}
}
