package bench

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type Span struct{ Start, End int }

type FuncDef struct {
	Name string
	Def  Span
	Doc  Span
	Body Span
}

func skipNonCode(src []byte, i int) int {
	n := len(src)
	if i+1 < n && src[i] == '/' && src[i+1] == '*' {
		j := bytes.Index(src[i+2:], []byte("*/"))
		if j < 0 {
			return n
		}
		return i + 2 + j + 2
	}
	if i+1 < n && src[i] == '/' && src[i+1] == '/' {
		j := bytes.IndexByte(src[i:], '\n')
		if j < 0 {
			return n
		}
		return i + j
	}
	if src[i] == '"' || src[i] == '\'' {
		q := src[i]
		j := i + 1
		for j < n && src[j] != q {
			if src[j] == '\\' {
				j++
			}
			j++
		}
		return min(j+1, n)
	}
	return i
}

func matchClose(src []byte, open int) (int, error) {
	o := src[open]
	c := byte(')')
	if o == '{' {
		c = '}'
	}
	depth := 0
	for i := open; i < len(src); {
		if j := skipNonCode(src, i); j != i {
			i = j
			continue
		}
		switch src[i] {
		case o:
			depth++
		case c:
			depth--
			if depth == 0 {
				return i + 1, nil
			}
		}
		i++
	}
	return 0, fmt.Errorf("unbalanced %q at offset %d", o, open)
}

func lineStart(src []byte, i int) int {
	return bytes.LastIndexByte(src[:i], '\n') + 1
}

func lineEnd(src []byte, i int) int {
	j := bytes.IndexByte(src[i:], '\n')
	if j < 0 {
		return len(src)
	}
	return i + j + 1
}

func FindFunc(src []byte, name string) (FuncDef, error) {
	re := regexp.MustCompile(`(?m)^[A-Za-z_][A-Za-z0-9_ \t\*]*\b` + regexp.QuoteMeta(name) + `[ \t]*\(|(?m)^` + regexp.QuoteMeta(name) + `[ \t]*\(`)
	for _, m := range re.FindAllIndex(src, -1) {
		openParen := m[1] - 1
		closeParen, err := matchClose(src, openParen)
		if err != nil {
			continue
		}
		k := closeParen
		for k < len(src) {
			if j := skipNonCode(src, k); j != k {
				k = j
				continue
			}
			if src[k] == ' ' || src[k] == '\t' || src[k] == '\n' || src[k] == '\r' {
				k++
				continue
			}
			break
		}
		if k >= len(src) || src[k] != '{' {
			continue
		}
		bodyEnd, err := matchClose(src, k)
		if err != nil {
			return FuncDef{}, err
		}
		start := lineStart(src, m[0])
		if bytes.HasPrefix(src[start:], []byte(name)) && start > 0 {
			prev := lineStart(src, start-1)
			if t := strings.TrimSpace(string(src[prev:start])); t != "" && !strings.HasSuffix(t, "*/") && !strings.HasPrefix(t, "#") {
				start = prev
			}
		}
		def := FuncDef{Name: name, Def: Span{start, lineEnd(src, bodyEnd-1)}, Body: Span{k, bodyEnd}}
		def.Doc = docAbove(src, start)
		return def, nil
	}
	return FuncDef{}, fmt.Errorf("definition of %s not found", name)
}

func docAbove(src []byte, off int) Span {
	if off == 0 {
		return Span{off, off}
	}
	prev := lineStart(src, off-1)
	if !strings.HasSuffix(strings.TrimSpace(string(src[prev:off])), "*/") {
		return Span{off, off}
	}
	j := bytes.LastIndex(src[:off], []byte("/*"))
	if j < 0 {
		return Span{off, off}
	}
	if ls := lineStart(src, j); len(bytes.TrimSpace(src[ls:j])) > 0 {
		return Span{off, off}
	}
	return Span{lineStart(src, j), off}
}

type Registration struct {
	Macro   string
	SQLName string
	Args    []string
	Span    Span
}

var regMacroRe = regexp.MustCompile(`(?m)^[ \t]*([A-Z][A-Z0-9_]*)\(`)

var regMacros = map[string]bool{
	"FUNCTION": true, "FUNCTION2": true, "VFUNCTION": true, "SFUNCTION": true,
	"DFUNCTION": true, "MFUNCTION": true, "INLINE_FUNC": true, "TEST_FUNC": true,
	"PURE_DATE": true, "JFUNCTION": true, "WAGGREGATE": true, "AGGREGATE": true,
	"AGGREGATE2": true, "LIKEFUNC": true, "STR_FUNCTION": true, "WFUNCTION": true,
}

func FindRegistrations(src []byte, sqlName string) []Registration {
	var out []Registration
	for _, r := range AllRegistrations(src) {
		if r.SQLName == sqlName {
			out = append(out, r)
		}
	}
	return out
}

func AllRegistrations(src []byte) []Registration {
	var out []Registration
	for _, m := range regMacroRe.FindAllSubmatchIndex(src, -1) {
		macro := string(src[m[2]:m[3]])
		if !regMacros[macro] {
			continue
		}
		end, err := matchClose(src, m[1]-1)
		if err != nil {
			continue
		}
		args := splitArgs(string(src[m[1] : end-1]))
		if len(args) == 0 {
			continue
		}
		out = append(out, Registration{
			Macro: macro, SQLName: args[0], Args: args,
			Span: Span{lineStart(src, m[0]+1), lineEnd(src, end-1)},
		})
	}
	return out
}

func splitArgs(s string) []string {
	var out []string
	depth, last := 0, 0
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[last:i]))
				last = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[last:]))
	return out
}

type CallbackStats struct {
	LOC  int
	Deps []string
}

var calleeRe = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)[ \t]*\(`)

var notCallee = map[string]bool{
	"if": true, "while": true, "for": true, "switch": true, "return": true,
	"sizeof": true, "assert": true, "testcase": true, "defined": true,
}

func internalCallees(src []byte, body string) []string {
	set := map[string]bool{}
	for _, m := range calleeRe.FindAllStringSubmatch(stripNonCode(body), -1) {
		id := m[1]
		if notCallee[id] || set[id] {
			continue
		}
		if (strings.HasPrefix(id, "sqlite3") && !strings.HasPrefix(id, "sqlite3_")) || definedIn(src, id) {
			set[id] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

func definedIn(src []byte, id string) bool {
	if regexp.MustCompile(`(?m)^[ \t]*#[ \t]*define[ \t]+` + regexp.QuoteMeta(id) + `\b`).Match(src) {
		return true
	}
	_, err := FindFunc(src, id)
	return err == nil
}

func stripNonCode(s string) string {
	b := []byte(s)
	var out []byte
	for i := 0; i < len(b); {
		if j := skipNonCode(b, i); j != i {
			for _, c := range b[i:j] {
				if c == '\n' {
					out = append(out, '\n')
				}
			}
			out = append(out, ' ')
			i = j
			continue
		}
		out = append(out, b[i])
		i++
	}
	return string(out)
}

func stripComments(s string) string {
	b := []byte(s)
	var out []byte
	for i := 0; i < len(b); {
		if b[i] == '/' && i+1 < len(b) && (b[i+1] == '*' || b[i+1] == '/') {
			j := skipNonCode(b, i)
			for _, c := range b[i:j] {
				if c == '\n' {
					out = append(out, '\n')
				}
			}
			i = j
			continue
		}
		out = append(out, b[i])
		i++
	}
	return string(out)
}

func countLOC(body string) int {
	n := 0
	for l := range strings.SplitSeq(stripComments(body), "\n") {
		if t := strings.TrimSpace(l); t != "" && t != "{" && t != "}" {
			n++
		}
	}
	return n
}

func MeasureCallbacks(src []byte, funcs []string) (CallbackStats, error) {
	st := CallbackStats{Deps: []string{}}
	deps := map[string]bool{}
	self := map[string]bool{}
	for _, f := range funcs {
		self[f] = true
	}
	for _, f := range funcs {
		d, err := FindFunc(src, f)
		if err != nil {
			return st, err
		}
		body := string(src[d.Body.Start:d.Body.End])
		st.LOC += countLOC(body)
		for _, c := range internalCallees(src, body) {
			if !self[c] {
				deps[c] = true
			}
		}
	}
	for k := range deps {
		st.Deps = append(st.Deps, k)
	}
	slices.Sort(st.Deps)
	return st, nil
}

const (
	EasyMaxLOC  = 25
	EasyMaxDeps = 2
	HardMinLOC  = 70
	HardMinDeps = 7
)

func ClassifyDifficulty(st CallbackStats) Difficulty {
	switch {
	case st.LOC > HardMinLOC || len(st.Deps) >= HardMinDeps:
		return Hard
	case st.LOC <= EasyMaxLOC && len(st.Deps) <= EasyMaxDeps:
		return Easy
	default:
		return Medium
	}
}
