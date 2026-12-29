package reforacle

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind int

const (
	tWS tokKind = iota
	tIdent
	tQIdent
	tString
	tBlob
	tNumber
	tPunct
)

type token struct {
	kind tokKind
	text string
}

var multiOps = []string{"->>", "->", "||", "<=", ">=", "<>", "!=", "==", "<<", ">>"}

func tokenize(s string) ([]token, error) {
	var out []token
	i := 0
	for i < len(s) {
		c := s[i]
		start := i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			for i < len(s) && strings.IndexByte(" \t\n\r\f", s[i]) >= 0 {
				i++
			}
			out = append(out, token{tWS, s[start:i]})
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				i = len(s)
			} else {
				i += j
			}
			out = append(out, token{tWS, s[start:i]})
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return nil, fmt.Errorf("unterminated comment at %d", i)
			}
			i += j + 4
			out = append(out, token{tWS, s[start:i]})
		case (c == 'x' || c == 'X') && i+1 < len(s) && s[i+1] == '\'':
			j, err := scanQuoted(s, i+1, '\'')
			if err != nil {
				return nil, err
			}
			i = j
			out = append(out, token{tBlob, s[start:i]})
		case c == '\'':
			j, err := scanQuoted(s, i, '\'')
			if err != nil {
				return nil, err
			}
			i = j
			out = append(out, token{tString, s[start:i]})
		case c == '"' || c == '`':
			j, err := scanQuoted(s, i, c)
			if err != nil {
				return nil, err
			}
			i = j
			out = append(out, token{tQIdent, s[start:i]})
		case c == '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("unterminated [identifier] at %d", i)
			}
			i += j + 1
			out = append(out, token{tQIdent, s[start:i]})
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1])):
			i = scanNumber(s, i)
			out = append(out, token{tNumber, s[start:i]})
		case isIdentStart(s, i):
			for i < len(s) && isIdentPart(s, i) {
				_, n := utf8.DecodeRuneInString(s[i:])
				i += n
			}
			out = append(out, token{tIdent, s[start:i]})
		default:
			op := ""
			for _, m := range multiOps {
				if strings.HasPrefix(s[i:], m) {
					op = m
					break
				}
			}
			if op == "" {
				_, n := utf8.DecodeRuneInString(s[i:])
				op = s[i : i+n]
			}
			i += len(op)
			out = append(out, token{tPunct, op})
		}
	}
	return out, nil
}

func scanQuoted(s string, i int, q byte) (int, error) {
	for j := i + 1; j < len(s); j++ {
		if s[j] == q {
			if j+1 < len(s) && s[j+1] == q {
				j++
				continue
			}
			return j + 1, nil
		}
	}
	return 0, fmt.Errorf("unterminated %c-quoted literal at %d", q, i)
}

func scanNumber(s string, i int) int {
	if s[i] == '0' && i+1 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X') {
		i += 2
		for i < len(s) && strings.IndexByte("0123456789abcdefABCDEF_", s[i]) >= 0 {
			i++
		}
		return i
	}
	for i < len(s) && (isDigit(s[i]) || s[i] == '_') {
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			i = j
			for i < len(s) && isDigit(s[i]) {
				i++
			}
		}
	}
	return i
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r == '_' || unicode.IsLetter(r) || r > 0x7f
}

func isIdentPart(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) || (r > 0x7f && !unicode.IsSpace(r))
}

type node struct {
	tok   *token
	group []node
	call  *call
}

func (n node) isWS() bool { return n.tok != nil && n.tok.kind == tWS }

type call struct {
	name   string
	args   [][]node
	window []node
}

var notCalls = map[string]bool{
	"VALUES": true, "IN": true, "AS": true, "OVER": true, "FROM": true, "EXISTS": true,
	"USING": true, "ON": true, "SELECT": true, "WHERE": true, "AND": true, "OR": true,
	"NOT": true, "JOIN": true, "WITH": true, "FILTER": true, "WINDOW": true, "BY": true,
	"THEN": true, "ELSE": true, "WHEN": true, "CASE": true, "END": true, "RECURSIVE": true,
	"IS": true, "LIKE": true, "GLOB": true, "BETWEEN": true, "UNION": true, "ALL": true,
	"DISTINCT": true, "INTO": true, "TABLE": true, "CAST": true, "INTERSECT": true,
	"EXCEPT": true, "LIMIT": true, "OFFSET": true, "HAVING": true, "GROUP": true, "ORDER": true,
	"PARTITION": true, "ROWS": true, "RANGE": true, "GROUPS": true, "PRECEDING": true,
	"FOLLOWING": true, "CURRENT": true, "ROW": true, "UNBOUNDED": true, "EXCLUDE": true,
	"ESCAPE": true, "MATCH": true, "REGEXP": true, "COLLATE": true, "ASC": true, "DESC": true,
	"NULLS": true, "RETURNING": true, "SET": true,
}

func parseSQL(s string) ([]node, error) {
	toks, err := tokenize(s)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	nodes, err := p.seq(false)
	if err != nil {
		return nil, err
	}
	if p.i != len(p.toks) {
		return nil, fmt.Errorf("unbalanced ')' at token %d", p.i)
	}
	return nodes, nil
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) nextSig(j int) int {
	for j < len(p.toks) && p.toks[j].kind == tWS {
		j++
	}
	return j
}

func (p *parser) isPunct(j int, s string) bool {
	return j < len(p.toks) && p.toks[j].kind == tPunct && p.toks[j].text == s
}

func (p *parser) seq(inGroup bool) ([]node, error) {
	var out []node
	for p.i < len(p.toks) {
		t := p.toks[p.i]
		switch {
		case t.kind == tPunct && t.text == ")":
			if inGroup {
				p.i++
			}
			return out, nil
		case t.kind == tPunct && t.text == "(":
			p.i++
			g, err := p.seq(true)
			if err != nil {
				return nil, err
			}
			out = append(out, node{group: g})
		case t.kind == tIdent && !notCalls[strings.ToUpper(t.text)] && p.isPunct(p.nextSig(p.i+1), "(") && !aliasPosition(out):
			c, err := p.call()
			if err != nil {
				return nil, err
			}
			out = append(out, node{call: c})
		default:
			tt := t
			out = append(out, node{tok: &tt})
			p.i++
		}
	}
	if inGroup {
		return nil, errors.New("missing ')'")
	}
	return out, nil
}

func aliasPosition(out []node) bool {
	s := sig(out)
	if len(s) == 0 {
		return false
	}
	last := s[len(s)-1]
	if last.tok == nil {
		return true
	}
	switch last.tok.kind {
	case tString, tBlob, tNumber, tQIdent:
		return true
	case tIdent:
		u := strings.ToUpper(last.tok.text)
		return u == "AS" || (!notCalls[u] && !joinWords[u])
	}
	return false
}

func (p *parser) call() (*call, error) {
	c := &call{name: p.toks[p.i].text}
	p.i = p.nextSig(p.i+1) + 1
	body, err := p.seq(true)
	if err != nil {
		return nil, fmt.Errorf("%s(: %w", c.name, err)
	}
	c.args = splitArgs(body)
	j := p.nextSig(p.i)
	if j < len(p.toks) && p.toks[j].kind == tIdent && strings.EqualFold(p.toks[j].text, "FILTER") {
		k := p.nextSig(j + 1)
		if p.isPunct(k, "(") {
			ws := p.toks[p.i:j]
			p.i = k + 1
			g, err := p.seq(true)
			if err != nil {
				return nil, err
			}
			for _, w := range ws {
				c.window = append(c.window, node{tok: &w})
			}
			ft := p.toks[j]
			c.window = append(c.window, node{tok: &ft})
			for _, w := range p.toks[j+1 : k] {
				c.window = append(c.window, node{tok: &w})
			}
			c.window = append(c.window, node{group: g})
			j = p.nextSig(p.i)
		}
	}
	if j < len(p.toks) && p.toks[j].kind == tIdent && strings.EqualFold(p.toks[j].text, "OVER") {
		for _, w := range p.toks[p.i : j+1] {
			c.window = append(c.window, node{tok: &w})
		}
		k := p.nextSig(j + 1)
		for _, w := range p.toks[j+1 : k] {
			c.window = append(c.window, node{tok: &w})
		}
		switch {
		case p.isPunct(k, "("):
			p.i = k + 1
			g, err := p.seq(true)
			if err != nil {
				return nil, err
			}
			c.window = append(c.window, node{group: g})
		case k < len(p.toks) && (p.toks[k].kind == tIdent || p.toks[k].kind == tQIdent):
			w := p.toks[k]
			c.window = append(c.window, node{tok: &w})
			p.i = k + 1
		default:
			return nil, fmt.Errorf("%s: OVER without a window", c.name)
		}
	}
	return c, nil
}

func splitArgs(body []node) [][]node {
	var args [][]node
	var cur []node
	empty := true
	for _, n := range body {
		if n.tok != nil && n.tok.kind == tPunct && n.tok.text == "," {
			args = append(args, cur)
			cur = nil
			continue
		}
		if !n.isWS() {
			empty = false
		}
		cur = append(cur, n)
	}
	if empty && len(args) == 0 {
		return nil
	}
	return append(args, cur)
}

func sig(nodes []node) []node {
	var out []node
	for _, n := range nodes {
		if !n.isWS() {
			out = append(out, n)
		}
	}
	return out
}

func walkCalls(nodes []node, f func(*call)) {
	for _, n := range nodes {
		switch {
		case n.call != nil:
			f(n.call)
			for _, a := range n.call.args {
				walkCalls(a, f)
			}
			walkCalls(n.call.window, f)
		case n.group != nil:
			walkCalls(n.group, f)
		}
	}
}

func hasTopLevelOrderBy(nodes []node) bool {
	s := sig(nodes)
	for i := 0; i+1 < len(s); i++ {
		if s[i].tok != nil && s[i+1].tok != nil && strings.EqualFold(s[i].tok.text, "ORDER") && strings.EqualFold(s[i+1].tok.text, "BY") {
			return true
		}
	}
	return false
}

func unquoteString(lit string) string {
	return strings.ReplaceAll(lit[1:len(lit)-1], "''", "'")
}

func quoteString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
