package bench

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

const (
	TermCallback   = "callback"
	TermIdentifier = "identifier"
	TermLiteral    = "literal"
	TermSQLName    = "sql-name"
)

type LeakTerm struct {
	Text    string `json:"text"`
	Kind    string `json:"kind"`
	Generic bool   `json:"generic,omitempty"`
	re      *regexp.Regexp
}

func (t *LeakTerm) regexp() *regexp.Regexp {
	if t.re != nil {
		return t.re
	}
	q := regexp.QuoteMeta(t.Text)
	switch {
	case t.Kind == TermLiteral:
		t.re = regexp.MustCompile(`"` + q + `"`)
	case t.Kind == TermSQLName && t.Generic:
		t.re = regexp.MustCompile(`(?i)\b` + q + `[ \t]*\(`)
	case t.Kind == TermSQLName:
		t.re = regexp.MustCompile(`\b` + q + `\b|\b` + regexp.QuoteMeta(strings.ToUpper(t.Text)) + `[ \t]*\(`)
	default:
		t.re = regexp.MustCompile(`\b` + q + `\b`)
	}
	return t.re
}

const DistinctiveTerms = 5

var genericSQLNames = map[string]bool{
	"abs": true, "sign": true, "hex": true, "upper": true, "lower": true, "round": true,
	"unicode": true, "char": true, "count": true, "min": true, "max": true, "ln": true,
	"log": true, "log10": true, "log2": true, "exp": true, "trim": true, "ltrim": true,
	"rtrim": true, "replace": true, "sum": true, "total": true, "avg": true, "substr": true,
	"substring": true, "instr": true, "concat": true, "length": true, "date": true,
	"time": true, "datetime": true, "strftime": true, "format": true, "printf": true,
	"random": true, "quote": true, "typeof": true, "like": true, "glob": true,
	"pi": true, "sqrt": true, "pow": true, "power": true, "mod": true, "floor": true,
	"ceil": true, "ceiling": true, "sin": true, "cos": true, "tan": true, "trunc": true,
}

func bodiesOf(src []byte, callbacks []string) (string, error) {
	var b strings.Builder
	for _, cb := range callbacks {
		d, err := FindFunc(src, cb)
		if err != nil {
			return "", err
		}
		b.Write(src[d.Def.Start:d.Def.End])
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func addedLines(diff string) string {
	var b strings.Builder
	for l := range strings.SplitSeq(diff, "\n") {
		t := strings.TrimSpace(strings.TrimPrefix(l, "+"))
		if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "//") {
			continue
		}
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			b.WriteString(l[1:])
			b.WriteByte('\n')
		}
	}
	return b.String()
}

var cWords = map[string]bool{
	"auto": true, "break": true, "case": true, "char": true, "const": true, "continue": true,
	"default": true, "double": true, "else": true, "enum": true, "extern": true, "float": true,
	"goto": true, "inline": true, "long": true, "register": true, "restrict": true, "return": true,
	"short": true, "signed": true, "sizeof": true, "static": true, "struct": true, "switch": true,
	"typedef": true, "union": true, "unsigned": true, "void": true, "volatile": true, "while": true,
	"NULL": true, "size_t": true, "int64_t": true, "uint64_t": true, "assert": true, "testcase": true,
	"defined": true, "ifdef": true, "ifndef": true, "endif": true, "define": true, "include": true,
}

var codeShapeRe = regexp.MustCompile(`[A-Z0-9_]`)

var (
	bodyIdentRe   = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]{3,}\b`)
	bodyLiteralRe = regexp.MustCompile(`"((?:[^"\\\n]|\\.){4,})"`)
)

func isCFamily(f string) bool {
	switch path.Ext(f) {
	case ".c", ".h", ".y":
		return true
	case ".in":
		e := path.Ext(strings.TrimSuffix(f, ".in"))
		return e == ".c" || e == ".h"
	}
	return false
}

func sealTerms(t Task, bodies string, ti *treeInfo) []LeakTerm {
	var terms []LeakTerm
	seen := map[string]bool{}
	add := func(lt LeakTerm) {
		k := lt.Kind + "\x00" + strings.ToLower(lt.Text)
		if !seen[k] {
			seen[k] = true
			terms = append(terms, lt)
		}
	}
	names := []string{t.SQLName}
	var callbacks []string
	if t.Mask != nil {
		names = append(names, t.Mask.Registrations...)
		callbacks = t.Mask.Callbacks
	}
	for _, n := range names {
		if csrc.IsIdent(n) {
			add(LeakTerm{Text: n, Kind: TermSQLName, Generic: genericSQLNames[strings.ToLower(n)]})
		}
	}
	for _, cb := range callbacks {
		add(LeakTerm{Text: cb, Kind: TermCallback})
	}
	if bodies == "" {
		return terms
	}

	var code, raw strings.Builder
	for _, f := range ti.files {
		if ti.prot[f] != core || !isCFamily(f) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(ti.root, f))
		if err != nil {
			continue
		}
		raw.Write(b)
		code.WriteString(stripNonCode(string(b)))
	}
	codeIDs := map[string]bool{}
	for _, m := range bodyIdentRe.FindAllString(code.String(), -1) {
		codeIDs[m] = true
	}
	rawText := raw.String()

	exclude := map[string]bool{}
	for _, n := range names {
		exclude[strings.ToLower(n)] = true
	}
	for _, cb := range callbacks {
		exclude[strings.ToLower(cb)] = true
	}
	type cand struct {
		text, kind string
	}
	var cands []cand
	cseen := map[string]bool{}
	for _, m := range bodyIdentRe.FindAllString(stripNonCode(bodies), -1) {
		if exclude[strings.ToLower(m)] || codeIDs[m] || cseen["i"+m] || cWords[m] ||
			strings.HasPrefix(m, "sqlite3_") || strings.HasPrefix(m, "SQLITE_") || !codeShapeRe.MatchString(m[1:]) {
			continue
		}
		cseen["i"+m] = true
		cands = append(cands, cand{m, TermIdentifier})
	}
	for _, m := range bodyLiteralRe.FindAllStringSubmatch(stripComments(bodies), -1) {
		lit := m[1]
		if exclude[strings.ToLower(lit)] || cseen["l"+lit] || strings.Contains(rawText, `"`+lit+`"`) {
			continue
		}
		cseen["l"+lit] = true
		cands = append(cands, cand{lit, TermLiteral})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if len(cands[i].text) != len(cands[j].text) {
			return len(cands[i].text) > len(cands[j].text)
		}
		return cands[i].text < cands[j].text
	})
	for i := 0; i < len(cands) && i < DistinctiveTerms; i++ {
		add(LeakTerm{Text: cands[i].text, Kind: cands[i].kind})
	}
	return terms
}
