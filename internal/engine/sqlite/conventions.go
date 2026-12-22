package sqlite

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
	"github.com/krishhna24/kcook/internal/engine"
)

type rule struct {
	id    string
	check func(f engine.SourceFile, clean []byte) []engine.Violation
}

func (r rule) ID() string { return r.id }

func (r rule) Check(f engine.SourceFile) []engine.Violation {
	vs := r.check(f, blankCommentsAndStrings(f.Src))
	for i := range vs {
		vs[i].Rule, vs[i].File = r.id, f.Path
	}
	return vs
}

func (Adapter) Conventions() []engine.ComplianceRule {
	return []engine.ComplianceRule{
		rule{"sqlite/registration-macro", checkRegistrationMacros},
		rule{"sqlite/callback-registered", checkCallbacksRegistered},
		rule{"sqlite/callback-static", checkCallbacksStatic},
		rule{"sqlite/no-raw-malloc", checkNoRawMalloc},
	}
}

var tableHeadRE = regexp.MustCompile(`\bFuncDef\s+(\w+)\s*\[\s*\w*\s*\]\s*=`)

type tableRow struct {
	macro, firstArg string
	off             int
}

func funcDefRows(clean []byte) []tableRow {
	var rows []tableRow
	for _, m := range tableHeadRE.FindAllIndex(clean, -1) {
		lo, hi, ok := initializerRange(clean, uint(m[1]))
		if !ok {
			continue
		}
		rows = append(rows, rowsIn(clean, int(lo)+1, int(hi)-1)...)
	}
	return rows
}

func rowsIn(clean []byte, lo, hi int) []tableRow {
	var rows []tableRow
	braces, parens := 0, 0
	atLineStart := true
	for i := lo; i < hi; i++ {
		c := clean[i]
		switch {
		case c == '\n':
			atLineStart = true
			continue
		case c == ' ' || c == '\t' || c == '\r':
			continue
		case c == '#' && atLineStart:
			for i < hi && clean[i] != '\n' {
				i++
			}
			i--
			continue
		}
		atLineStart = false
		switch {
		case c == '{':
			braces++
		case c == '}':
			braces--
		case c == '(':
			parens++
		case c == ')':
			parens--
		case csrc.IsIdentStart(c) && braces == 0 && parens == 0:
			j := i
			for j < hi && csrc.IsIdentByte(clean[j]) {
				j++
			}
			name := string(clean[i:j])
			k := j
			for k < hi && isSpace(clean[k]) {
				k++
			}
			if k < hi && clean[k] == '(' {
				rows = append(rows, tableRow{macro: name, firstArg: firstArg(clean[k+1 : hi]), off: i})
			}
			i = j - 1
		}
	}
	return rows
}

func firstArg(s []byte) string {
	depth := 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return strings.TrimSpace(string(s[:i]))
			}
			depth--
		case ',':
			if depth == 0 {
				return strings.TrimSpace(string(s[:i]))
			}
		}
	}
	return ""
}

func checkRegistrationMacros(f engine.SourceFile, clean []byte) []engine.Violation {
	var vs []engine.Violation
	for _, r := range funcDefRows(clean) {
		if _, ok := layouts[r.macro]; ok {
			continue
		}
		hint := ""
		if r.macro == "AGGREGATE" {
			hint = " (aggregates use WAGGREGATE(zName, nArg, arg, nc, xStep, xFinal, xValue, xInverse, flags))"
		}
		vs = append(vs, engine.Violation{
			Kind:   "undeclared_identifier",
			Line:   csrc.LineOf(f.Src, r.off),
			Symbol: r.macro,
			Message: fmt.Sprintf("%s is not a SQLite registration macro%s; known macros: %s",
				r.macro, hint, strings.Join(slices.Sorted(maps.Keys(layouts)), ", ")),
		})
	}
	return vs
}

var callbackDefRE = regexp.MustCompile(
	`\bvoid\s+(\w+)\s*\(\s*sqlite3_context\s*\*\s*\w*\s*,\s*int\s*\w*\s*,\s*sqlite3_value\s*\*\s*\*\s*\w*\s*\)\s*\{`)

var staticRE = regexp.MustCompile(`\bstatic\b`)

type callbackDef struct {
	name     string
	off      int
	isStatic bool
}

func callbackDefs(clean []byte) []callbackDef {
	var defs []callbackDef
	for _, m := range callbackDefRE.FindAllSubmatchIndex(clean, -1) {
		start := bytes.LastIndexAny(clean[:m[0]], ";{}") + 1
		specs := string(clean[start:m[0]])
		defs = append(defs, callbackDef{
			name:     string(clean[m[2]:m[3]]),
			off:      m[2],
			isStatic: staticRE.MatchString(specs),
		})
	}
	return defs
}

func referenced(clean []byte, name string) bool {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
	for _, m := range re.FindAllIndex(clean, -1) {
		before := bytes.TrimRight(clean[:m[0]], " \t\r\n*")
		if !bytes.HasSuffix(before, []byte("void")) {
			return true
		}
	}
	return false
}

func pastedNames(clean []byte) map[string]bool {
	names := map[string]bool{}
	for _, r := range funcDefRows(clean) {
		for _, suffix := range layouts[r.macro].pasted {
			names[r.firstArg+suffix] = true
		}
	}
	return names
}

func checkCallbacksRegistered(f engine.SourceFile, clean []byte) []engine.Violation {
	pasted := pastedNames(clean)
	var vs []engine.Violation
	for _, d := range callbackDefs(clean) {
		if pasted[d.name] || referenced(clean, d.name) {
			continue
		}
		vs = append(vs, engine.Violation{
			Kind:   "registration_missing",
			Line:   csrc.LineOf(f.Src, d.off),
			Symbol: d.name,
			Message: fmt.Sprintf("callback %s has the xFunc signature but is not registered in any FuncDef table "+
				"(add e.g. FUNCTION(name, nArg, 0, 0, %s) to aBuiltinFunc[])", d.name, d.name),
		})
	}
	return vs
}

func checkCallbacksStatic(f engine.SourceFile, clean []byte) []engine.Violation {
	var vs []engine.Violation
	for _, d := range callbackDefs(clean) {
		if d.isStatic {
			continue
		}
		vs = append(vs, engine.Violation{
			Kind:    "compliance",
			Line:    csrc.LineOf(f.Src, d.off),
			Symbol:  d.name,
			Message: fmt.Sprintf("callback %s should be static: built-in callbacks are file-local in SQLite", d.name),
		})
	}
	return vs
}

var rawAllocRE = regexp.MustCompile(`\b(malloc|calloc|realloc|free|strdup)\s*\(`)

func checkNoRawMalloc(f engine.SourceFile, clean []byte) []engine.Violation {
	var vs []engine.Violation
	for _, m := range rawAllocRE.FindAllSubmatchIndex(clean, -1) {
		before := bytes.TrimRight(clean[:m[0]], " \t")
		if bytes.HasSuffix(before, []byte(".")) || bytes.HasSuffix(before, []byte("->")) {
			continue
		}
		name := string(clean[m[2]:m[3]])
		vs = append(vs, engine.Violation{
			Kind:    "compliance",
			Line:    csrc.LineOf(f.Src, m[0]),
			Symbol:  name,
			Message: fmt.Sprintf("raw %s(); use sqlite3_malloc64/sqlite3_free (or sqlite3DbMallocRaw) instead", name),
		})
	}
	return vs
}

func blankCommentsAndStrings(src []byte) []byte {
	out := bytes.Clone(src)
	blank := func(i int) {
		if out[i] != '\n' {
			out[i] = ' '
		}
	}
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			j := bytes.Index(out[i+2:], []byte("*/"))
			end := len(out)
			if j >= 0 {
				end = i + 2 + j + 2
			}
			for k := i; k < end; k++ {
				blank(k)
			}
			i = end - 1
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				blank(i)
			}
		case c == '"' || c == '\'':
			j := i + 1
			for ; j < len(out) && out[j] != c && out[j] != '\n'; j++ {
				if out[j] == '\\' && j+1 < len(out) {
					blank(j)
					j++
				}
				blank(j)
			}
			i = j
		}
	}
	return out
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
