package bench

import (
	"fmt"
	"strings"
	"testing"
)

func TestBlankCommentsKeepsLinesAndOpcodes(t *testing.T) {
	src := []byte("#define X 1 /* frobnicate\n  spans */ + 2\ncase OP_Frob: /* same as TK_FROB, frobnicate() */\nchar *s = \"/* frobnicate */\";\n")
	terms := []LeakTerm{{Text: "frobnicate", Kind: TermSQLName}}
	out, lines := blankComments(src, terms)
	want := "#define X 1 /*\n*/ + 2\ncase OP_Frob: /* same as TK_FROB, frobnicate() */\nchar *s = \"/* frobnicate */\";\n"
	if string(out) != want || fmt.Sprint(lines) != "[1]" {
		t.Errorf("got %q lines %v\nwant %q", out, lines, want)
	}
}

func TestBlankLongComment(t *testing.T) {
	var b strings.Builder
	b.WriteString("/*\n")
	for i := range LongComment {
		if i == 5 {
			b.WriteString("** until we introduced the frobnicate() function.\n")
		} else {
			fmt.Fprintf(&b, "** rule %d\n", i)
		}
	}
	b.WriteString("*/\nint x;\n")
	terms := []LeakTerm{{Text: "frobnicate", Kind: TermSQLName}}
	out, lines := blankComments([]byte(b.String()), terms)
	want := strings.Replace(b.String(), "** until we introduced the frobnicate() function.", "**", 1)
	if string(out) != want || fmt.Sprint(lines) != "[1]" {
		t.Errorf("got\n%s\nlines %v", out, lines)
	}
}

func TestPPBalance(t *testing.T) {
	if n := ppBalance([]byte("#ifndef A\n/* #if x */\n# if B\n#endif\n#else\n#endif /* A */\n")); n != 0 {
		t.Errorf("balanced input: %d", n)
	}
	if n := ppBalance([]byte("#ifndef A\nint x;\n")); n != 1 {
		t.Errorf("unbalanced input: %d", n)
	}
}
