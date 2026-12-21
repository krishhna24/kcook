package index

import (
	"fmt"
	"os"
	"strings"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestDumpTree(t *testing.T) {
	src := []byte(os.Getenv("KCOOK_DUMP_SRC"))
	if path := os.Getenv("KCOOK_DUMP"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		src = b
	}
	if len(src) == 0 {
		t.Skip("set KCOOK_DUMP=<file> or KCOOK_DUMP_SRC=<code>")
	}
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	pf, err := p.Parse(File{Path: "dump.c"}, src)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	var b strings.Builder
	var walk func(n *sitter.Node, field string, depth int)
	walk = func(n *sitter.Node, field string, depth int) {
		label := n.Kind()
		if field != "" {
			label = field + ": " + label
		}
		if n.NamedChildCount() == 0 {
			label += "  " + fmt.Sprintf("%q", pf.Text(n))
		}
		fmt.Fprintf(&b, "%4d %s%s\n", Line(n), strings.Repeat("  ", depth), label)
		for i := range n.NamedChildCount() {
			walk(n.NamedChild(i), n.FieldNameForNamedChild(uint32(i)), depth+1)
		}
	}
	walk(pf.Tree.RootNode(), "", 0)
	t.Log("\n" + b.String())
}
