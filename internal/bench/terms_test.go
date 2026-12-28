package bench

import (
	"testing"
)

func TestTermMatching(t *testing.T) {
	for _, c := range []struct {
		term LeakTerm
		text string
		want bool
	}{
		{LeakTerm{Text: "timediff", Kind: TermSQLName}, "SELECT timediff(a,b)", true},
		{LeakTerm{Text: "timediff", Kind: TermSQLName}, "the timediff function", true},
		{LeakTerm{Text: "timediff", Kind: TermSQLName}, "SELECT TIMEDIFF (a,b)", true},
		{LeakTerm{Text: "timediff", Kind: TermSQLName}, "static double timeDiff(struct timeval *p)", false},
		{LeakTerm{Text: "json_object", Kind: TermSQLName}, "case JSON_OBJECT: {", false},
		{LeakTerm{Text: "json_object", Kind: TermSQLName}, "x_json_object_y", false},
		{LeakTerm{Text: "count", Kind: TermSQLName, Generic: true}, "SELECT COUNT(*)", true},
		{LeakTerm{Text: "count", Kind: TermSQLName, Generic: true}, "the row count is", false},
		{LeakTerm{Text: "frobFunc", Kind: TermCallback}, "frobFuncs", false},
		{LeakTerm{Text: "bad %s", Kind: TermLiteral}, `err("bad %s")`, true},
		{LeakTerm{Text: "bad %s", Kind: TermLiteral}, `bad %s`, false},
	} {
		if got := c.term.regexp().MatchString(c.text); got != c.want {
			t.Errorf("%s %q on %q: %v", c.term.Kind, c.term.Text, c.text, got)
		}
	}
}
