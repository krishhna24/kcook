package characterize

import (
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

var cKeywords = map[string]bool{
	"auto": true, "break": true, "case": true, "char": true, "const": true, "continue": true,
	"default": true, "do": true, "double": true, "else": true, "enum": true, "extern": true,
	"float": true, "for": true, "goto": true, "if": true, "inline": true, "int": true,
	"long": true, "register": true, "restrict": true, "return": true, "short": true,
	"signed": true, "sizeof": true, "static": true, "struct": true, "switch": true,
	"typedef": true, "union": true, "unsigned": true, "void": true, "volatile": true,
	"while": true, "_Bool": true,
}

func IsCKeyword(s string) bool { return cKeywords[s] }

var multiCharOps = []string{
	"<<=", ">>=", "...",
	"->", "++", "--", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||",
	"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
}

func NormalizeBody(text string, keep map[string]bool) ([]string, error) {
	toks := lexC(dropPreprocessor(stripComments(text)))

	open := -1
	for i, t := range toks {
		if t.kind == tokPunct && t.text == "{" {
			open = i
			break
		}
	}
	if open < 0 {
		return nil, errors.New("normalize: no function body ('{') found")
	}
	depth, end := 0, -1
	for i := open; i < len(toks) && end < 0; i++ {
		if toks[i].kind != tokPunct {
			continue
		}
		switch toks[i].text {
		case "{":
			depth++
		case "}":
			depth--
			if depth == 0 {
				end = i
			}
		}
	}
	if end < 0 {
		return nil, errors.New("normalize: unbalanced braces in function body")
	}

	var lines, cur []string
	flush := func() {
		if len(cur) > 0 {
			lines = append(lines, strings.Join(cur, " "))
			cur = cur[:0]
		}
	}
	parens := 0
	for _, t := range toks[open+1 : end] {
		word := t.text
		switch t.kind {
		case tokIdent:
			if !keep[word] && !cKeywords[word] {
				word = "_"
			}
		case tokNumber, tokString, tokChar:
			word = "#"
		}
		switch {
		case t.kind != tokPunct:
			cur = append(cur, word)
		case word == "(":
			parens++
			cur = append(cur, word)
		case word == ")":
			parens = max(parens-1, 0)
			cur = append(cur, word)
		case word == ";" && parens == 0, word == "{":
			cur = append(cur, word)
			flush()
		case word == "}":
			flush()
			cur = append(cur, word)
			flush()
		default:
			cur = append(cur, word)
		}
	}
	flush()
	return lines, nil
}

type tokKind int

const (
	tokIdent tokKind = iota
	tokNumber
	tokString
	tokChar
	tokPunct
)

type cToken struct {
	kind tokKind
	text string
}

func stripComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch {
		case s[i] == '"' || s[i] == '\'':
			j := skipLiteral(s, i)
			b.WriteString(s[i:j])
			i = j
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				end = len(s) - i - 2
			}
			b.WriteByte(' ')
			b.WriteString(strings.Repeat("\n", strings.Count(s[i:i+2+end], "\n")))
			i = min(i+2+end+2, len(s))
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func dropPreprocessor(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	cont := false
	for _, l := range lines {
		directive := cont || strings.HasPrefix(strings.TrimLeft(l, " \t"), "#")
		cont = directive && strings.HasSuffix(strings.TrimRight(l, " \t\r"), "\\")
		if !directive {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func skipLiteral(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j + 1
		case '\n':
			return j
		}
	}
	return len(s)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func lexC(s string) []cToken {
	var out []cToken
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case csrc.IsIdentStart(c):
			j := i + 1
			for j < len(s) && csrc.IsIdentByte(s[j]) {
				j++
			}
			out = append(out, cToken{tokIdent, s[i:j]})
			i = j
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1])):
			j := i + 1
			for j < len(s) && (csrc.IsIdentByte(s[j]) || s[j] == '.' ||
				(s[j] == '+' || s[j] == '-') && strings.ContainsRune("eEpP", rune(s[j-1]))) {
				j++
			}
			out = append(out, cToken{tokNumber, s[i:j]})
			i = j
		case c == '"' || c == '\'':
			j := skipLiteral(s, i)
			k := tokString
			if c == '\'' {
				k = tokChar
			}
			out = append(out, cToken{k, s[i:j]})
			i = j
		default:
			op := s[i : i+1]
			for _, m := range multiCharOps {
				if strings.HasPrefix(s[i:], m) {
					op = m
					break
				}
			}
			out = append(out, cToken{tokPunct, op})
			i += len(op)
		}
	}
	return out
}

func MineTemplates(skels []Skeleton, opts TemplateOptions) []Template {
	minContent := opts.MinContentLines
	if minContent <= 0 {
		minContent = DefaultMinContentLines
	}
	topK := opts.TopK
	if topK <= 0 {
		topK = DefaultTopK
	}
	sorted := slices.Clone(skels)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Callback < sorted[j].Callback })

	type merged struct {
		t       Template
		support map[string]bool
	}
	byLines := map[string]*merged{}
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			a, b := sorted[i], sorted[j]
			lines, content := pairTemplate(a.Lines, b.Lines)
			if content < minContent {
				continue
			}
			key := strings.Join(lines, "\n")
			m := byLines[key]
			if m == nil {
				m = &merged{t: Template{Lines: lines, ContentLines: content}, support: map[string]bool{}}
				byLines[key] = m
			}
			m.support[a.Callback] = true
			m.support[b.Callback] = true
		}
	}

	out := make([]Template, 0, len(byLines))
	for _, m := range byLines {
		m.t.Support = sortedSet(m.support)
		out = append(out, m.t)
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if len(x.Support) != len(y.Support) {
			return len(x.Support) > len(y.Support)
		}
		if x.ContentLines != y.ContentLines {
			return x.ContentLines > y.ContentLines
		}
		return strings.Join(x.Lines, "\n") < strings.Join(y.Lines, "\n")
	})
	if len(out) > topK {
		out = out[:topK]
	}
	return out
}

func pairTemplate(a, b []string) ([]string, int) {
	n, m := len(a), len(b)
	L := make([][]int, n+1)
	for i := range L {
		L[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				L[i][j] = L[i+1][j+1] + 1
			} else {
				L[i][j] = max(L[i+1][j], L[i][j+1])
			}
		}
	}

	var lines []string
	content, gap := 0, false
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			if gap {
				lines = append(lines, Hole)
				gap = false
			}
			lines = append(lines, a[i])
			if a[i] != "{" && a[i] != "}" {
				content++
			}
			i++
			j++
		case L[i+1][j] >= L[i][j+1]:
			i++
			gap = true
		default:
			j++
			gap = true
		}
	}
	if gap || i < n || j < m {
		lines = append(lines, Hole)
	}
	return lines, content
}
