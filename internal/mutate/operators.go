package mutate

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsc "github.com/tree-sitter/tree-sitter-c/bindings/go"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/csrc"
)

type Operator string

const (
	ROR Operator = "ROR"
	OBO Operator = "OBO"
	NCD Operator = "NCD"
	DST Operator = "DST"
	RTS Operator = "RTS"
	NEG Operator = "NEG"
	SDL Operator = "SDL"
)

type OperatorDoc struct {
	Code Operator `json:"code"`
	Name string   `json:"name"`
	Doc  string   `json:"doc"`
}

var OperatorDocs = []OperatorDoc{
	{ROR, "relational boundary", "A binary < becomes <=, <= becomes <, > becomes >=, >= becomes >. One mutant per comparison."},
	{OBO, "off-by-one", "A decimal or hex integer literal N becomes N+1 and N-1 (two mutants, written as the new value with the original suffix; a negative value is parenthesized). A subscript a[i] whose index is not a literal becomes a[i+1] and a[i-1]. Literals that are themselves a subscript index (argv[0]) get only the literal mutants."},
	{NCD, "dropped NULL check", "An if whose condition mentions SQLITE_NULL, or tests a pointer assigned from sqlite3_value_text/text16/blob in the same callback for ==0 / ==NULL / !p, and whose then-branch returns, is removed (its else-branch, if any, takes its place). An if whose whole condition is a single X!=SQLITE_NULL test, with no else, is replaced by its then-branch (the guarded code runs unconditionally)."},
	{DST, "destructor swap", "SQLITE_TRANSIENT becomes SQLITE_STATIC and SQLITE_STATIC becomes SQLITE_TRANSIENT. TRANSIENT->STATIC lets SQLite keep a pointer to a buffer the callback frees or reuses; STATIC->TRANSIENT is usually only slower, so those mutants tend to survive (and are often equivalent)."},
	{RTS, "result type swap", "A call to sqlite3_result_int64 or sqlite3_result_int becomes sqlite3_result_double, and sqlite3_result_double becomes sqlite3_result_int64 (the argument is converted implicitly)."},
	{NEG, "negated condition", "The condition c of an if, while, do-while, for, or ?: becomes !(c)."},
	{SDL, "statement deletion", "An expression statement, return, break, continue or goto is deleted (the whole line when it stands alone in a block, otherwise replaced by an empty statement ';'). The last statement of the body is not deleted when it is a bare return."},
}

var skipCalls = map[string]bool{
	"assert": true, "testcase": true, "UNUSED_PARAMETER": true, "UNUSED_PARAMETER2": true,
	"VVA_ONLY": true, "SQLITE_DEBUG": true, "assert_json_is_valid": true,
	"assert_nc": true,
}

type Mutant struct {
	ID         string   `json:"id"`
	Task       string   `json:"task"`
	Function   string   `json:"function"`
	Callback   string   `json:"callback"`
	File       string   `json:"file"`
	Operator   Operator `json:"operator"`
	Line       int      `json:"line"`
	Col        int      `json:"col"`
	Original   string   `json:"original"`
	Mutated    string   `json:"mutated"`
	start, end int
}

func (m Mutant) Location() string {
	return fmt.Sprintf("%s:%d:%d (%s)", m.File, m.Line, m.Col, m.Callback)
}

func (m Mutant) Apply(src []byte) []byte {
	out := make([]byte, 0, len(src)+len(m.Mutated))
	out = append(out, src[:m.start]...)
	out = append(out, m.Mutated...)
	return append(out, src[m.end:]...)
}

func (m Mutant) Diff(src []byte) string {
	return unifiedDiff(m.File, src, m.start, m.end, m.Mutated)
}

func (m Mutant) Span() (int, int) { return m.start, m.end }

var cLanguage = sitter.NewLanguage(tsc.Language())

func Generate(t bench.Task, src []byte) ([]Mutant, error) {
	if t.Mask == nil || len(t.Mask.Callbacks) == 0 {
		return nil, fmt.Errorf("%s: task has no callbacks to mutate", t.ID)
	}
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(cLanguage); err != nil {
		return nil, err
	}
	tree := p.Parse(src, nil)
	if tree == nil {
		return nil, fmt.Errorf("%s: tree-sitter returned no tree", t.Mask.File)
	}
	defer tree.Close()

	var all []Mutant
	seen := map[string]bool{}
	for _, cb := range t.Mask.Callbacks {
		def, err := bench.FindFunc(src, cb)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.ID, err)
		}
		body := tree.RootNode().NamedDescendantForByteRange(uint(def.Body.Start), uint(def.Body.End))
		if body == nil || body.Kind() != "compound_statement" || int(body.StartByte()) != def.Body.Start || int(body.EndByte()) != def.Body.End {
			return nil, fmt.Errorf("%s: tree-sitter did not find the body of %s as one compound statement", t.ID, cb)
		}
		g := &gen{src: src, body: body, cb: cb, task: t}
		g.valuePtrs = valuePointers(string(src[def.Body.Start:def.Body.End]))
		g.walk(body)
		slices.SortStableFunc(g.out, func(a, b Mutant) int {
			return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(opIndex(a.Operator), opIndex(b.Operator)))
		})
		for _, m := range g.out {
			key := fmt.Sprintf("%d\x00%d\x00%s", m.start, m.end, m.Mutated)
			if seen[key] {
				continue
			}
			sum := sha256.Sum256(m.Apply(src))
			fk := "file\x00" + string(sum[:])
			if seen[fk] {
				continue
			}
			seen[key], seen[fk] = true, true
			all = append(all, m)
		}
	}
	return all, nil
}

func opIndex(o Operator) int {
	for i, d := range OperatorDocs {
		if d.Code == o {
			return i
		}
	}
	return len(OperatorDocs)
}

type gen struct {
	src       []byte
	body      *sitter.Node
	cb        string
	task      bench.Task
	valuePtrs map[string]bool
	out       []Mutant
}

func (g *gen) text(n *sitter.Node) string { return n.Utf8Text(g.src) }

func (g *gen) add(op Operator, start, end int, repl, variant string) {
	if l := string(g.src[lineStartOf(g.src, start):lineEndOf(g.src, start)]); strings.Contains(l, "OPTIMIZATION-IF-") {
		return
	}
	line, col := lineCol(g.src, start)
	id := fmt.Sprintf("%s.%s.%d.%d", g.task.SQLName, op, line, col)
	if variant != "" {
		id += "." + variant
	}
	g.out = append(g.out, Mutant{
		ID: id, Task: g.task.ID, Function: g.task.SQLName, Callback: g.cb, File: g.task.Mask.File,
		Operator: op, Line: line, Col: col,
		Original: string(g.src[start:end]), Mutated: repl, start: start, end: end,
	})
}

func (g *gen) walk(n *sitter.Node) {
	if n.IsError() || n.IsMissing() {
		return
	}
	switch n.Kind() {
	case "preproc_def", "preproc_function_def", "preproc_call", "preproc_include", "comment", "string_literal", "char_literal":
		return
	case "call_expression":
		if f := n.ChildByFieldName("function"); f != nil && skipCalls[g.text(f)] {
			return
		}
	}
	if g.inPreprocCondition(n) {
		return
	}
	if !n.HasError() {
		g.visit(n)
	}
	for i := range n.ChildCount() {
		if c := n.Child(i); c != nil {
			g.walk(c)
		}
	}
}

func (g *gen) inPreprocCondition(n *sitter.Node) bool {
	for c, p := n, n.Parent(); p != nil && c.Id() != g.body.Id(); c, p = p, p.Parent() {
		switch p.Kind() {
		case "preproc_if", "preproc_elif", "preproc_ifdef", "preproc_elifdef":
			if cond := p.ChildByFieldName("condition"); cond != nil && cond.Id() == c.Id() {
				return true
			}
		}
	}
	return false
}

var rorSwap = map[string]string{"<": "<=", "<=": "<", ">": ">=", ">=": ">"}

func (g *gen) visit(n *sitter.Node) {
	switch n.Kind() {
	case "binary_expression":
		if op := n.ChildByFieldName("operator"); op != nil {
			if r, ok := rorSwap[g.text(op)]; ok {
				g.add(ROR, int(op.StartByte()), int(op.EndByte()), r, "")
			}
		}
	case "number_literal":
		g.literal(n)
	case "subscript_expression":
		if idx := n.ChildByFieldName("index"); idx != nil && idx.Kind() != "number_literal" {
			s, e := int(idx.StartByte()), int(idx.EndByte())
			t := g.text(idx)
			g.add(OBO, s, e, t+"+1", "p")
			g.add(OBO, s, e, t+"-1", "m")
		}
	case "identifier":
		switch g.text(n) {
		case "SQLITE_TRANSIENT":
			g.add(DST, int(n.StartByte()), int(n.EndByte()), "SQLITE_STATIC", "")
		case "SQLITE_STATIC":
			g.add(DST, int(n.StartByte()), int(n.EndByte()), "SQLITE_TRANSIENT", "")
		}
	case "call_expression":
		if f := n.ChildByFieldName("function"); f != nil && f.Kind() == "identifier" {
			s, e := int(f.StartByte()), int(f.EndByte())
			switch g.text(f) {
			case "sqlite3_result_int64", "sqlite3_result_int":
				g.add(RTS, s, e, "sqlite3_result_double", "")
			case "sqlite3_result_double":
				g.add(RTS, s, e, "sqlite3_result_int64", "")
			}
		}
	case "if_statement":
		g.nullCheck(n)
		g.negate(n)
	case "while_statement", "do_statement", "for_statement", "conditional_expression":
		g.negate(n)
	case "expression_statement", "return_statement", "break_statement", "continue_statement", "goto_statement":
		g.deleteStmt(n)
	}
}

var intLit = regexp.MustCompile(`^(0[xX][0-9a-fA-F]+|[0-9]+)([uUlL]*)$`)

func (g *gen) literal(n *sitter.Node) {
	t := g.text(n)
	m := intLit.FindStringSubmatch(t)
	if m == nil {
		return
	}
	hex := strings.HasPrefix(m[1], "0x") || strings.HasPrefix(m[1], "0X")
	v, err := strconv.ParseInt(m[1], 0, 64)
	if err != nil || v == 1<<63-1 {
		return
	}
	format := func(x int64) string {
		var s string
		if hex && x >= 0 {
			s = fmt.Sprintf("0x%x", x)
		} else {
			s = strconv.FormatInt(x, 10)
		}
		s += m[2]
		if x < 0 {
			s = "(" + s + ")"
		}
		return s
	}
	s, e := int(n.StartByte()), int(n.EndByte())
	g.add(OBO, s, e, format(v+1), "p")
	g.add(OBO, s, e, format(v-1), "m")
}

func (g *gen) negate(n *sitter.Node) {
	c := n.ChildByFieldName("condition")
	if c == nil {
		return
	}
	if c.Kind() == "parenthesized_expression" && c.NamedChildCount() == 1 {
		c = c.NamedChild(0)
	}
	if c == nil || c.Kind() == "comment" {
		return
	}
	g.add(NEG, int(c.StartByte()), int(c.EndByte()), "!("+g.text(c)+")", "")
}

var (
	reNullEq   = regexp.MustCompile(`==\s*SQLITE_NULL\b|\bSQLITE_NULL\s*==`)
	reNullNe   = regexp.MustCompile(`^(?:[^&|?]*!=\s*SQLITE_NULL|\s*SQLITE_NULL\s*!=[^&|?]*)$`)
	rePtrGuard = regexp.MustCompile(`^\s*(?:(\w+)\s*==\s*(?:0|NULL)|(?:0|NULL)\s*==\s*(\w+)|!\s*(\w+))\s*$`)
	reValueAsg = regexp.MustCompile(`\b(\w+)\s*=\s*(?:\([^;=]*\)\s*)?sqlite3_value_(?:text|text16|blob)\s*\(`)
	reReturn   = regexp.MustCompile(`\breturn\b`)
)

func valuePointers(body string) map[string]bool {
	out := map[string]bool{}
	for _, m := range reValueAsg.FindAllStringSubmatch(body, -1) {
		out[m[1]] = true
	}
	return out
}

func (g *gen) nullCheck(n *sitter.Node) {
	c := n.ChildByFieldName("condition")
	then := n.ChildByFieldName("consequence")
	if c == nil || then == nil {
		return
	}
	inner := g.text(c)
	if c.Kind() == "parenthesized_expression" && c.NamedChildCount() == 1 {
		inner = g.text(c.NamedChild(0))
	}
	alt := n.ChildByFieldName("alternative")
	returns := reReturn.MatchString(g.text(then))
	isGuard := false
	if reNullEq.MatchString(inner) {
		isGuard = true
	} else if m := rePtrGuard.FindStringSubmatch(inner); m != nil {
		v := m[1] + m[2] + m[3]
		isGuard = g.valuePtrs[v]
	}
	if isGuard && returns {
		repl := ""
		if alt != nil {
			if alt.NamedChildCount() == 0 {
				return
			}
			repl = g.text(alt.NamedChild(alt.NamedChildCount() - 1))
		}
		g.replaceStmt(NCD, n, repl)
		return
	}
	if alt == nil && reNullNe.MatchString(inner) {
		g.replaceStmt(NCD, n, g.text(then))
	}
}

func (g *gen) deleteStmt(n *sitter.Node) {
	if n.Kind() == "expression_statement" {
		if n.NamedChildCount() == 0 {
			return
		}
		e := n.NamedChild(0)
		if e.Kind() == "call_expression" {
			if f := e.ChildByFieldName("function"); f != nil && skipCalls[g.text(f)] {
				return
			}
		}
	}
	if n.Kind() == "return_statement" && n.NamedChildCount() == 0 {
		if p := n.Parent(); p != nil && p.Id() == g.body.Id() && n.NextNamedSibling() == nil {
			return
		}
	}
	g.replaceStmt(SDL, n, "")
}

func (g *gen) replaceStmt(op Operator, n *sitter.Node, repl string) {
	s, e := int(n.StartByte()), int(n.EndByte())
	inBlock := false
	if p := n.Parent(); p != nil {
		switch p.Kind() {
		case "compound_statement", "case_statement", "preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif":
			inBlock = true
		}
	}
	if repl == "" && !inBlock {
		repl = ";"
	}
	if repl == "" {
		ls := lineStartOf(g.src, s)
		le := lineEndOf(g.src, e)
		if strings.TrimSpace(string(g.src[ls:s])) == "" && strings.TrimSpace(string(g.src[e:le])) == "" {
			s, e = ls, le
		}
	}
	g.add(op, s, e, repl, "")
}

func lineStartOf(src []byte, i int) int {
	for i > 0 && src[i-1] != '\n' {
		i--
	}
	return i
}

func lineEndOf(src []byte, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	if i < len(src) {
		i++
	}
	return i
}

func lineCol(src []byte, off int) (int, int) {
	line := csrc.LineOf(src, off)
	return line, off - lineStartOf(src, off) + 1
}

func Select(ms []Mutant, perOp int) []Mutant {
	if perOp <= 0 {
		return ms
	}
	groups := map[string][]int{}
	var order []string
	for i, m := range ms {
		k := m.Task + "\x00" + string(m.Operator)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}
	keep := map[int]bool{}
	for _, k := range order {
		idx := groups[k]
		n := len(idx)
		if n <= perOp {
			for _, i := range idx {
				keep[i] = true
			}
			continue
		}
		for j := range perOp {
			keep[idx[j*n/perOp]] = true
		}
	}
	var out []Mutant
	for i, m := range ms {
		if keep[i] {
			out = append(out, m)
		}
	}
	return out
}
