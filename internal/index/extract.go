package index

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func Extract(pf *ParsedFile, guards GuardMap) ([]Symbol, []Ref, error) {
	rq, err := compiledRefQuery()
	if err != nil {
		return nil, nil, err
	}
	root := pf.Tree.RootNode()
	cur := root.Walk()
	defer cur.Close()
	qc := sitter.NewQueryCursor()
	defer qc.Close()

	x := &extractor{pf: pf, guards: guards, cur: cur, qc: qc, rq: rq}
	x.items(root)
	return x.syms, x.refs, nil
}

type extractor struct {
	pf     *ParsedFile
	guards GuardMap
	cur    *sitter.TreeCursor
	qc     *sitter.QueryCursor
	rq     *refQ
	syms   []Symbol
	refs   []Ref
}

func (x *extractor) items(n *sitter.Node) {
	for _, c := range n.NamedChildren(x.cur) {
		x.item(&c)
	}
}

func (x *extractor) item(c *sitter.Node) {
	switch c.Kind() {
	case "function_definition":
		x.funcDef(c)
	case "declaration":
		x.declaration(c)
	case "preproc_def", "preproc_function_def":
		x.macro(c)
	case "type_definition":
		x.typedef(c)
	case "struct_specifier":
		x.structSpec(c)
	case "ERROR":
		x.errorItems(c)
	case "compound_statement":
		if x.holdsDefs(c) {
			x.items(c)
		}
	case "preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif", "preproc_elifdef",
		"linkage_specification", "declaration_list":
		x.items(c)
	}
}

func (x *extractor) holdsDefs(n *sitter.Node) bool {
	for _, c := range n.NamedChildren(x.cur) {
		switch c.Kind() {
		case "function_definition":
			return true
		case "preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif", "preproc_elifdef":
			if x.holdsDefs(&c) {
				return true
			}
		}
	}
	return false
}

func (x *extractor) errorItems(n *sitter.Node) {
	children := n.NamedChildren(x.cur)
	skip := uint(0)
	for i := range children {
		c := &children[i]
		switch {
		case c.EndByte() <= skip:
			continue
		case c.StartByte() < skip:
			x.liftDefs(c, skip)
			continue
		}
		if k := c.Kind(); k == "function_declarator" || k == "pointer_declarator" {
			if end, ok := x.recoverFunc(children, i); ok {
				skip = end
				continue
			}
		}
		x.item(c)
	}
}

func (x *extractor) recoverFunc(children []sitter.Node, i int) (uint, bool) {
	d := &children[i]
	name, isFunc := declName(d)
	if name == nil || !isFunc || cKeywords[x.pf.Text(name)] {
		return 0, false
	}
	open, closing, ok := scanBody(x.pf.Src, d.EndByte())
	if !ok {
		return 0, false
	}
	start, static := d.StartByte(), false
	for j := i - 1; j >= 0; j-- {
		k := children[j].Kind()
		if !specifierKinds[k] {
			break
		}
		start = children[j].StartByte()
		static = static || k == "storage_class_specifier" && x.pf.Text(&children[j]) == "static"
	}
	s := Symbol{
		Name:       x.pf.Text(name),
		Kind:       KindFunc,
		File:       x.pf.File.Path,
		StartLine:  lineAt(x.pf.Src, start),
		EndLine:    lineAt(x.pf.Src, closing),
		NameOffset: int(name.StartByte()),
		Static:     static,
		Signature:  collapse(string(x.pf.Src[start:open])),
	}
	s.Guards = x.guards.At(s.StartLine)
	s.ID = NewSymbolID(s.File, s.Kind, s.Name, s.NameOffset)
	x.syms = append(x.syms, s)
	parent := d.Parent()
	nested := x.rangeRefs(s.ID, d, parent, open, closing+1)
	for k := range nested {
		x.funcDef(&nested[k])
	}
	return closing + 1, true
}

func (x *extractor) liftDefs(n *sitter.Node, from uint) {
	for _, c := range n.NamedChildren(x.cur) {
		switch {
		case c.EndByte() <= from:
		case c.StartByte() >= from && (c.Kind() == "function_definition" || c.Kind() == "ERROR"):
			x.item(&c)
		default:
			x.liftDefs(&c, from)
		}
	}
}

var specifierKinds = map[string]bool{
	"storage_class_specifier": true, "type_qualifier": true, "primitive_type": true,
	"type_identifier": true, "sized_type_specifier": true, "struct_specifier": true,
	"union_specifier": true, "enum_specifier": true, "attribute_specifier": true,
}

func scanBody(src []byte, from uint) (open, closing uint, ok bool) {
	depth := 0
	var skipStack []bool
	skipping := func() bool {
		for _, s := range skipStack {
			if s {
				return true
			}
		}
		return false
	}
	lineStart := true
	for i := int(from); i < len(src); i++ {
		c := src[i]
		if lineStart && (c == ' ' || c == '\t') {
			continue
		}
		if lineStart && c == '#' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			k := j
			for k < len(src) && src[k] >= 'a' && src[k] <= 'z' {
				k++
			}
			switch string(src[j:k]) {
			case "if", "ifdef", "ifndef":
				skipStack = append(skipStack, false)
			case "elif", "else", "elifdef", "elifndef":
				if n := len(skipStack); n > 0 {
					skipStack[n-1] = true
				}
			case "endif":
				if n := len(skipStack); n > 0 {
					skipStack = skipStack[:n-1]
				}
			}
			for i < len(src) && (src[i] != '\n' || src[i-1] == '\\') {
				i++
			}
			lineStart = true
			continue
		}
		lineStart = c == '\n'
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return 0, 0, false
			}
			i += end + 3
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			lineStart = true
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case skipping():
		case c == ';' && depth == 0:
			return 0, 0, false
		case c == '{':
			if depth == 0 {
				open = uint(i)
			}
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return open, uint(i), true
			}
			if depth < 0 {
				return 0, 0, false
			}
		}
	}
	return 0, 0, false
}

func lineAt(src []byte, off uint) int { return 1 + bytes.Count(src[:off], []byte{'\n'}) }

func (x *extractor) funcDef(n *sitter.Node) {
	decl := n.ChildByFieldName("declarator")
	name, isFunc := declName(decl)
	if name == nil || cKeywords[x.pf.Text(name)] || !isFunc && x.tagInError(n) {
		return
	}
	end := n.EndByte()
	body := n.ChildByFieldName("body")
	if body != nil {
		end = body.StartByte()
	}
	sig := collapse(string(x.pf.Src[n.StartByte():end]))
	self := len(x.syms)
	id := x.add(n, name, KindFunc, x.isStatic(n), sig)
	x.structIn(n.ChildByFieldName("type"))
	if body == nil {
		return
	}
	nested := x.rangeRefs(id, decl, body, body.StartByte(), body.EndByte())
	if len(nested) == 0 {
		return
	}
	x.syms[self].EndLine = x.lineBefore(body, nested[0].StartByte())
	for i := range nested {
		x.funcDef(&nested[i])
	}
}

func (x *extractor) lineBefore(body *sitter.Node, limit uint) int {
	from := body.StartByte()
	var comments [][2]uint
	for _, c := range body.NamedChildren(x.cur) {
		if c.StartByte() >= limit {
			break
		}
		if c.Kind() == "comment" {
			comments = append(comments, [2]uint{c.StartByte(), c.EndByte()})
		} else if c.EndByte() <= limit {
			from = c.EndByte()
		}
	}
	end := from
	for i := from; i < limit; i++ {
		inComment := slices.ContainsFunc(comments, func(c [2]uint) bool { return c[0] <= i && i < c[1] })
		if !inComment && x.pf.Src[i] == '}' {
			end = i
		}
	}
	return lineAt(x.pf.Src, end)
}

func (x *extractor) tagInError(n *sitter.Node) bool {
	for _, c := range n.NamedChildren(x.cur) {
		if c.Kind() == "ERROR" {
			switch strings.TrimSpace(x.pf.Text(&c)) {
			case "struct", "union", "enum":
				return true
			}
		}
	}
	return false
}

func (x *extractor) declaration(n *sitter.Node) {
	x.structIn(n.ChildByFieldName("type"))
	decls := n.ChildrenByFieldName("declarator", x.cur)
	if len(decls) == 0 {
		return
	}
	static, extern := x.isStatic(n), x.hasStorage(n, "extern")
	for i := range decls {
		d := &decls[i]
		name, isFunc := declName(d)
		if name == nil || cKeywords[x.pf.Text(name)] {
			continue
		}
		if !isFunc {
			x.addExtern(n, name, KindGlobal, static, extern, "")
			continue
		}
		var sig string
		if len(decls) == 1 {
			sig = string(x.pf.Src[n.StartByte():n.EndByte()])
		} else {
			sig = string(x.pf.Src[n.StartByte():decls[0].StartByte()]) + x.pf.Text(d)
		}
		sig = strings.TrimSpace(sig)
		sig = strings.TrimSuffix(sig, ";")
		x.addExtern(n, name, KindProto, static, extern, collapse(sig))
	}
}

func (x *extractor) macro(n *sitter.Node) {
	if name := n.ChildByFieldName("name"); name != nil {
		x.add(n, name, KindMacro, false, "")
	}
}

func (x *extractor) typedef(n *sitter.Node) {
	x.structIn(n.ChildByFieldName("type"))
	decls := n.ChildrenByFieldName("declarator", x.cur)
	for i := range decls {
		if name, _ := declName(&decls[i]); name != nil && !cKeywords[x.pf.Text(name)] {
			x.add(n, name, KindTypedef, false, "")
		}
	}
}

func (x *extractor) structIn(t *sitter.Node) {
	if t != nil && t.Kind() == "struct_specifier" {
		x.structSpec(t)
	}
}

func (x *extractor) structSpec(n *sitter.Node) {
	name := n.ChildByFieldName("name")
	if name == nil || n.ChildByFieldName("body") == nil {
		return
	}
	x.add(n, name, KindStruct, false, "")
}

func (x *extractor) add(n, name *sitter.Node, kind SymbolKind, static bool, sig string) SymbolID {
	return x.addExtern(n, name, kind, static, false, sig)
}

func (x *extractor) addExtern(n, name *sitter.Node, kind SymbolKind, static, extern bool, sig string) SymbolID {
	s := Symbol{
		Name:       x.pf.Text(name),
		Kind:       kind,
		File:       x.pf.File.Path,
		StartLine:  Line(n),
		EndLine:    lastLine(n),
		NameOffset: int(name.StartByte()),
		Static:     static,
		Extern:     extern,
		Signature:  sig,
	}
	s.Guards = x.guards.At(s.StartLine)
	s.ID = NewSymbolID(s.File, s.Kind, s.Name, s.NameOffset)
	x.syms = append(x.syms, s)
	return s.ID
}

func (x *extractor) isStatic(n *sitter.Node) bool { return x.hasStorage(n, "static") }

func (x *extractor) hasStorage(n *sitter.Node, class string) bool {
	for _, c := range n.NamedChildren(x.cur) {
		if c.Kind() == "storage_class_specifier" && x.pf.Text(&c) == class {
			return true
		}
	}
	return false
}

func (x *extractor) rangeRefs(from SymbolID, decl, root *sitter.Node, lo, hi uint) (nested []sitter.Node) {
	type use struct {
		name  string
		kind  RefKind
		start uint
		line  int
	}
	var uses []use
	calls := map[uint]bool{}
	sc := scopes{}
	bodyEnd := hi
	if params := paramList(decl); params != nil {
		for _, p := range params.NamedChildren(x.cur) {
			switch p.Kind() {
			case "parameter_declaration":
				if name, _ := declName(p.ChildByFieldName("declarator")); name != nil {
					sc.add(x.pf.Text(name), lo, bodyEnd, false)
				}
			case "identifier":
				sc.add(x.pf.Text(&p), lo, bodyEnd, false)
			}
		}
	}
	matches := x.qc.Matches(x.rq.q, root, x.pf.Src)
	for m := matches.Next(); m != nil; m = matches.Next() {
		for _, c := range m.Captures {
			if st := c.Node.StartByte(); st < lo || st >= hi {
				continue
			}
			var kind RefKind
			switch uint(c.Index) {
			case x.rq.call:
				kind = RefCall
				calls[c.Node.StartByte()] = true
			case x.rq.ident:
				kind = RefIdent
			case x.rq.typ:
				kind = RefType
			case x.rq.decl:
				x.localDecl(&sc, &c.Node, false, bodyEnd)
				continue
			case x.rq.tdef:
				x.localDecl(&sc, &c.Node, true, bodyEnd)
				continue
			case x.rq.fdef:
				if k := len(nested); k == 0 || c.Node.StartByte() >= nested[k-1].EndByte() {
					nested = append(nested, c.Node)
				}
				continue
			case x.rq.param:
				if name, _ := declName(c.Node.ChildByFieldName("declarator")); name != nil {
					end := c.Node.EndByte()
					if p := c.Node.Parent(); p != nil {
						end = p.EndByte()
					}
					sc.add(x.pf.Text(name), name.StartByte(), end, false)
				}
				continue
			default:
				continue
			}
			uses = append(uses, use{x.pf.Text(&c.Node), kind, c.Node.StartByte(), Line(&c.Node)})
		}
	}
	sort.SliceStable(uses, func(i, j int) bool { return uses[i].start < uses[j].start })
	uses = slices.DeleteFunc(uses, func(u use) bool {
		return slices.ContainsFunc(nested, func(f sitter.Node) bool { return f.StartByte() <= u.start && u.start < f.EndByte() })
	})

	type key struct {
		name string
		kind RefKind
	}
	seen := map[key]int{}
	for _, u := range uses {
		if u.kind == RefIdent && calls[u.start] {
			continue
		}
		local := sc.covers(u.name, u.start, u.kind == RefType)
		k := key{u.name, u.kind}
		if i, ok := seen[k]; ok {
			r := &x.refs[i]
			if r.Local && !local {
				r.Local, r.Line = false, u.line
			}
			continue
		}
		seen[k] = len(x.refs)
		x.refs = append(x.refs, Ref{From: from, ToName: u.name, Kind: u.kind, File: x.pf.File.Path, Line: u.line, Local: local})
	}
	return nested
}

func (x *extractor) localDecl(sc *scopes, n *sitter.Node, typedef bool, bodyEnd uint) {
	if !typedef && x.hasStorage(n, "extern") {
		return
	}
	end := bodyEnd
	for p := n.Parent(); p != nil; p = p.Parent() {
		if k := p.Kind(); k == "compound_statement" || k == "for_statement" {
			end = p.EndByte()
			break
		}
	}
	for _, d := range n.ChildrenByFieldName("declarator", x.cur) {
		name, isFunc := declName(&d)
		if name == nil || isFunc && !typedef {
			continue
		}
		sc.add(x.pf.Text(name), name.StartByte(), end, typedef)
	}
}

type scopes map[string][]span

type span struct {
	start, end uint
	typ        bool
}

func (s scopes) add(name string, start, end uint, typ bool) {
	s[name] = append(s[name], span{start, end, typ})
}

func (s scopes) covers(name string, at uint, typ bool) bool {
	for _, sp := range s[name] {
		if sp.typ == typ && sp.start <= at && at < sp.end {
			return true
		}
	}
	return false
}

func paramList(n *sitter.Node) *sitter.Node {
	var params *sitter.Node
	for n != nil {
		switch n.Kind() {
		case "function_declarator":
			params = n.ChildByFieldName("parameters")
			n = n.ChildByFieldName("declarator")
		case "pointer_declarator", "array_declarator", "init_declarator":
			n = n.ChildByFieldName("declarator")
		case "parenthesized_declarator", "attributed_declarator":
			n = firstDeclarator(n)
		default:
			return params
		}
	}
	return params
}

func declName(n *sitter.Node) (name *sitter.Node, isFunc bool) {
	inner := ""
	for n != nil {
		switch n.Kind() {
		case "identifier", "type_identifier":
			return n, inner == "function_declarator"
		case "function_declarator", "pointer_declarator", "array_declarator":
			inner = n.Kind()
			n = n.ChildByFieldName("declarator")
		case "init_declarator":
			n = n.ChildByFieldName("declarator")
		case "parenthesized_declarator", "attributed_declarator":
			n = firstDeclarator(n)
		default:
			return nil, false
		}
	}
	return nil, false
}

func firstDeclarator(n *sitter.Node) *sitter.Node {
	for i := range n.NamedChildCount() {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "attribute_specifier", "attribute_declaration", "ms_call_modifier", "ms_based_modifier":
			continue
		}
		return c
	}
	return nil
}

func lastLine(n *sitter.Node) int {
	end := n.EndPosition()
	if end.Column == 0 && end.Row > n.StartPosition().Row {
		return int(end.Row)
	}
	return int(end.Row) + 1
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

var cKeywords = map[string]bool{
	"auto": true, "break": true, "case": true, "char": true, "const": true, "continue": true,
	"default": true, "do": true, "double": true, "else": true, "enum": true, "extern": true,
	"float": true, "for": true, "goto": true, "if": true, "inline": true, "int": true,
	"long": true, "register": true, "restrict": true, "return": true, "short": true,
	"signed": true, "sizeof": true, "static": true, "struct": true, "switch": true,
	"typedef": true, "union": true, "unsigned": true, "void": true, "volatile": true,
	"while": true, "_Bool": true, "_Complex": true, "_Noreturn": true, "_Thread_local": true,
}
