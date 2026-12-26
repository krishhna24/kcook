package clangref

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/krishhna24/kcook/internal/index"
)

type TU struct {
	Clang string
	Dir   string
	File  string
	Args  []string
	Label string
	Root  string
	Map   Mapper
}

type tuResult struct {
	syms     []Symbol
	edges    []Edge
	astBytes int64
}

type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func extractTU(ctx context.Context, tu TU) (*tuResult, error) {
	if tu.Map == nil {
		tu.Map = dirMapper(tu.Root, tu.Dir)
	}
	args := append([]string{"-fsyntax-only", "-w", "-Xclang", "-ast-dump=json"}, tu.Args...)
	args = append(args, tu.File)
	cmd := exec.CommandContext(ctx, tu.Clang, args...)
	cmd.Dir = tu.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("clangref: start %s: %w", tu.Clang, err)
	}
	cr := &countingReader{r: out}
	w, werr := newWalker(tu)
	if werr == nil {
		werr = w.run(bufio.NewReaderSize(cr, 1<<20))
	}
	_, _ = io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("clangref: clang %s: %w\n%s", tu.File, err, tail(stderr.String(), 2000))
	}
	if werr != nil {
		return nil, fmt.Errorf("clangref: decode %s: %w", tu.File, werr)
	}
	res := w.finish()
	res.astBytes = cr.n.Load()
	return res, nil
}

func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

type bareLoc struct {
	ok             bool
	off, line, col int
	tok            int
	file           string
	macroArg       bool
}

type loc struct {
	exp, spell bareLoc
	macro      bool
}

type node struct {
	parent                     *node
	callee                     bool
	id, kind, name, storage    string
	tag                        string
	qualType, argType          string
	refKind, refName, refID    string
	memberRef                  string
	complete, implicit         bool
	loc, begin, end            loc
	entered, hasInner, sawBody bool
	owner                      int
	rec                        int
	top                        bool
}

type pendingRef struct {
	owner     int
	class     Class
	name      string
	to        int
	tag       bool
	line      int
	macro     string
	macroArg  bool
	macroBody bool
}

type macroSite struct {
	owner  int
	name   string
	line   int
	nested bool
}

type siteKey struct {
	owner  int
	file   string
	off    int
	nested string
}

type symAux struct {
	col     int
	physLen int
	dead    bool
	hasInit bool
}

type walker struct {
	tu     TU
	dec    *jsontext.Decoder
	file   string
	line   int
	main   *srcFile
	lm     lineMap
	mdefs  macroDefs
	other  map[string]*srcFile
	seen   map[string]bool
	defsOf map[string]macroDefs

	syms []Symbol
	aux  []symAux

	owners   []int
	funcDef  map[string]int
	funcDecl map[string]int
	statics  map[string]bool
	topVar   map[string]string
	varDef   map[string]int
	localVar map[string]int
	typedefs map[string]int
	tags     map[string]int
	fieldRec map[string]int
	macroSym map[string]int
	ext      map[string]int

	refs  []pendingRef
	sites map[siteKey]macroSite
}

func newWalker(tu TU) (*walker, error) {
	mainPath := tu.File
	if !filepath.IsAbs(mainPath) {
		mainPath = filepath.Join(tu.Dir, mainPath)
	}
	mf, err := readSrcFile(mainPath)
	if err != nil {
		return nil, err
	}
	return &walker{
		tu:       tu,
		main:     mf,
		lm:       buildLineMap(tu.File, mf),
		mdefs:    scanDefines(mf),
		other:    map[string]*srcFile{},
		seen:     map[string]bool{},
		defsOf:   map[string]macroDefs{},
		funcDef:  map[string]int{},
		funcDecl: map[string]int{},
		statics:  map[string]bool{},
		topVar:   map[string]string{},
		varDef:   map[string]int{},
		localVar: map[string]int{},
		typedefs: map[string]int{},
		tags:     map[string]int{},
		fieldRec: map[string]int{},
		macroSym: map[string]int{},
		ext:      map[string]int{},
		sites:    map[siteKey]macroSite{},
	}, nil
}

func (w *walker) run(r io.Reader) error {
	w.dec = jsontext.NewDecoder(r, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	for {
		k := w.dec.PeekKind()
		if k == 0 {
			_, err := w.dec.ReadToken()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if k != '{' {
			if err := w.dec.SkipValue(); err != nil {
				return err
			}
			continue
		}
		if err := w.readNode(nil, false); err != nil {
			return err
		}
	}
}

func (w *walker) setFile() error {
	f, err := w.str()
	w.file = f
	if f != w.tu.File {
		w.seen[f] = true
	}
	return err
}

func (w *walker) owner() int {
	if len(w.owners) == 0 {
		return -1
	}
	return w.owners[len(w.owners)-1]
}

func (w *walker) str() (string, error) {
	if w.dec.PeekKind() != '"' {
		return "", w.dec.SkipValue()
	}
	t, err := w.dec.ReadToken()
	if err != nil {
		return "", err
	}
	return t.String(), nil
}

func (w *walker) num() (int, error) {
	if w.dec.PeekKind() != '0' {
		return 0, w.dec.SkipValue()
	}
	t, err := w.dec.ReadToken()
	if err != nil {
		return 0, err
	}
	v, err := t.Int()
	return int(v), err
}

func (w *walker) boolv() (bool, error) {
	k := w.dec.PeekKind()
	if k != 't' && k != 'f' {
		return false, w.dec.SkipValue()
	}
	t, err := w.dec.ReadToken()
	if err != nil {
		return false, err
	}
	return t.Bool(), nil
}

func (w *walker) object(fn func(key string) error) error {
	if w.dec.PeekKind() != '{' {
		return w.dec.SkipValue()
	}
	if _, err := w.dec.ReadToken(); err != nil {
		return err
	}
	for w.dec.PeekKind() != '}' {
		kt, err := w.dec.ReadToken()
		if err != nil {
			return err
		}
		if err := fn(kt.String()); err != nil {
			return err
		}
	}
	_, err := w.dec.ReadToken()
	return err
}

func (w *walker) bareField(b *bareLoc, k string) error {
	var err error
	switch k {
	case "offset":
		b.off, err = w.num()
		b.ok = true
	case "file":
		err = w.setFile()
	case "line":
		w.line, err = w.num()
	case "col":
		b.col, err = w.num()
	case "tokLen":
		b.tok, err = w.num()
	case "isMacroArgExpansion":
		b.macroArg, err = w.boolv()
	default:
		err = w.dec.SkipValue()
	}
	return err
}

func (w *walker) readBare() (bareLoc, error) {
	var b bareLoc
	err := w.object(func(k string) error { return w.bareField(&b, k) })
	if b.ok {
		b.file, b.line = w.file, w.line
	}
	return b, err
}

func (w *walker) readLoc() (loc, error) {
	var l loc
	var bare bareLoc
	err := w.object(func(k string) error {
		var err error
		switch k {
		case "spellingLoc":
			l.spell, err = w.readBare()
			l.macro = true
		case "expansionLoc":
			l.exp, err = w.readBare()
			l.macro = true
		default:
			err = w.bareField(&bare, k)
		}
		return err
	})
	if err != nil {
		return l, err
	}
	if !l.macro {
		if bare.ok {
			bare.file, bare.line = w.file, w.line
		}
		l.exp, l.spell = bare, bare
	}
	if l.macro && l.exp.ok {
		w.noteMacro(l)
	}
	return l, nil
}

func (w *walker) readRange() (begin, end loc, err error) {
	err = w.object(func(k string) error {
		var err error
		switch k {
		case "begin":
			begin, err = w.readLoc()
		case "end":
			end, err = w.readLoc()
		default:
			err = w.dec.SkipValue()
		}
		return err
	})
	return begin, end, err
}

func (w *walker) readQualType() (string, error) {
	var qt string
	err := w.object(func(k string) error {
		if k == "qualType" {
			var err error
			qt, err = w.str()
			return err
		}
		return w.dec.SkipValue()
	})
	return qt, err
}

func (w *walker) noteMacro(l loc) {
	o := w.owner()
	if o < 0 {
		return
	}
	key := siteKey{owner: o, file: l.exp.file, off: l.exp.off}
	if _, ok := w.sites[key]; !ok {
		if f := w.fileOf(l.exp.file); f != nil {
			if name := f.token(l.exp.off, l.exp.tok); name != "" {
				_, line := w.position(l.exp)
				w.sites[key] = macroSite{owner: o, name: name, line: line}
			}
		}
	}
	if l.spell.ok && l.spell.file == w.tu.File {
		if name, ok := w.mdefs.byLine[w.main.lineOf(l.spell.off)]; ok {
			nk := siteKey{owner: o, nested: name}
			if _, seen := w.sites[nk]; !seen {
				_, line := w.position(l.exp)
				w.sites[nk] = macroSite{owner: o, name: name, line: line, nested: true}
			}
		}
	}
}

func (w *walker) fileOf(name string) *srcFile {
	if name == w.tu.File {
		return w.main
	}
	return w.otherFile(name)
}

func (w *walker) otherFile(name string) *srcFile {
	if f, ok := w.other[name]; ok {
		return f
	}
	p := name
	if !filepath.IsAbs(p) {
		p = filepath.Join(w.tu.Dir, p)
	}
	f, _ := readSrcFile(p)
	w.other[name] = f
	return f
}

func (w *walker) position(b bareLoc) (string, int) {
	if !b.ok {
		return "", 0
	}
	if b.file == w.tu.File {
		name, line := w.lm.presumed(w.main.lineOf(b.off))
		return w.tu.Map(name), line
	}
	return w.tu.Map(b.file), b.line
}

func (w *walker) readNode(parent *node, callee bool) error {
	if _, err := w.dec.ReadToken(); err != nil {
		return err
	}
	n := &node{parent: parent, callee: callee, owner: -1, rec: -1}
	n.top = parent == nil || parent.kind == "TranslationUnitDecl"
	for w.dec.PeekKind() != '}' {
		kt, err := w.dec.ReadToken()
		if err != nil {
			return err
		}
		switch k := kt.String(); k {
		case "id":
			n.id, err = w.str()
		case "kind":
			n.kind, err = w.str()
		case "name":
			n.name, err = w.str()
		case "storageClass":
			n.storage, err = w.str()
		case "tagUsed":
			n.tag, err = w.str()
		case "loc":
			n.loc, err = w.readLoc()
		case "range":
			n.begin, n.end, err = w.readRange()
		case "type":
			n.qualType, err = w.readQualType()
		case "argType":
			n.argType, err = w.readQualType()
		case "referencedDecl":
			err = w.object(func(k string) error {
				var err error
				switch k {
				case "id":
					n.refID, err = w.str()
				case "kind":
					n.refKind, err = w.str()
				case "name":
					n.refName, err = w.str()
				default:
					err = w.dec.SkipValue()
				}
				return err
			})
		case "referencedMemberDecl":
			n.memberRef, err = w.str()
		case "completeDefinition":
			n.complete, err = w.boolv()
		case "isImplicit":
			n.implicit, err = w.boolv()
		case "decl", "ownedTagDecl", "foundReferencedDecl":
			err = w.dec.SkipValue()
		case "inner":
			err = w.readChildren(n)
		default:
			switch w.dec.PeekKind() {
			case '{', '[':
				w.enter(n)
				err = w.readAny(n)
			default:
				err = w.dec.SkipValue()
			}
		}
		if err != nil {
			return err
		}
	}
	if _, err := w.dec.ReadToken(); err != nil {
		return err
	}
	w.enter(n)
	w.exit(n)
	return nil
}

func (w *walker) readChildren(n *node) error {
	w.enter(n)
	n.hasInner = true
	if w.dec.PeekKind() != '[' {
		return w.dec.SkipValue()
	}
	if _, err := w.dec.ReadToken(); err != nil {
		return err
	}
	for i := 0; w.dec.PeekKind() != ']'; i++ {
		if w.dec.PeekKind() != '{' {
			if err := w.dec.SkipValue(); err != nil {
				return err
			}
			continue
		}
		callee := false
		switch n.kind {
		case "CallExpr":
			callee = i == 0
		case "ImplicitCastExpr", "ParenExpr":
			callee = n.callee && i == 0
		}
		if err := w.readNode(n, callee); err != nil {
			return err
		}
	}
	_, err := w.dec.ReadToken()
	return err
}

func (w *walker) readAny(parent *node) error {
	switch w.dec.PeekKind() {
	case '{':
		return w.readNode(parent, false)
	case '[':
		if _, err := w.dec.ReadToken(); err != nil {
			return err
		}
		for w.dec.PeekKind() != ']' {
			if err := w.readAny(parent); err != nil {
				return err
			}
		}
		_, err := w.dec.ReadToken()
		return err
	}
	return w.dec.SkipValue()
}

func (w *walker) inFunction() bool {
	for _, o := range w.owners {
		if w.syms[o].Kind == index.KindFunc {
			return true
		}
	}
	return false
}

func (w *walker) newSym(n *node, kind index.SymbolKind) int {
	pl := n.loc.exp
	if !pl.ok {
		pl = n.begin.exp
	}
	file, line := w.position(pl)
	_, start := w.position(n.begin.exp)
	_, end := w.position(n.end.exp)
	if start == 0 {
		start = line
	}
	if end == 0 {
		end = line
	}
	phys := -1
	if pl.ok && pl.file == w.tu.File {
		phys = len(w.main.line(w.main.lineOf(pl.off)))
	}
	w.syms = append(w.syms, Symbol{
		Name: n.name, Kind: kind, File: file, Line: line, StartLine: start,
		EndLine: end, NameOffset: -1, Static: n.storage == "static", Defined: true, TU: w.tu.Label,
	})
	col := max(pl.col-1, 0)
	w.aux = append(w.aux, symAux{col: col, physLen: phys})
	return len(w.syms) - 1
}

func (w *walker) typeRefs(owner int, qt string, line int) {
	if owner < 0 || qt == "" {
		return
	}
	if i := strings.Index(qt, "(unnamed"); i >= 0 {
		qt = qt[:i]
	}
	qualTypeNames(qt, func(name string, tag bool) {
		w.refs = append(w.refs, pendingRef{owner: owner, class: ClassType, name: name, to: -1, tag: tag, line: line})
	})
}

func (w *walker) useLine(n *node) (loc, int) {
	l := n.begin
	if !l.exp.ok {
		l = n.loc
	}
	_, line := w.position(l.exp)
	return l, line
}

func (w *walker) enter(n *node) {
	if n.entered {
		return
	}
	n.entered = true
	if n.parent != nil && n.parent.kind == "RecordDecl" {
		n.rec = n.parent.rec
	}
	o := w.owner()
	switch n.kind {
	case "FunctionDecl":
		if !n.top || n.name == "" {
			return
		}
		if n.storage == "static" {
			w.statics[n.name] = true
		}
		n.owner = w.newSym(n, index.KindFunc)
		w.owners = append(w.owners, n.owner)
		_, line := w.useLine(n)
		w.typeRefs(n.owner, n.qualType, line)
	case "CompoundStmt":
		if p := n.parent; p != nil && p.kind == "FunctionDecl" && p.owner >= 0 {
			p.sawBody = true
		}
	case "VarDecl":
		_, line := w.useLine(n)
		if n.top {
			if n.name == "" {
				return
			}
			w.topVar[n.id] = n.name
			n.owner = w.newSym(n, index.KindGlobal)
			w.owners = append(w.owners, n.owner)
			w.typeRefs(n.owner, n.qualType, line)
			return
		}
		w.typeRefs(o, n.qualType, line)
		if n.storage == "static" && o >= 0 {
			n.owner = w.newSym(n, index.KindGlobal)
			w.syms[n.owner].Local = true
			w.localVar[n.id] = n.owner
			w.owners = append(w.owners, n.owner)
		}
	case "ParmVarDecl", "CStyleCastExpr", "CompoundLiteralExpr", "VAArgExpr":
		_, line := w.useLine(n)
		w.typeRefs(o, n.qualType, line)
	case "UnaryExprOrTypeTraitExpr":
		_, line := w.useLine(n)
		w.typeRefs(o, n.argType, line)
	case "TypedefDecl":
		if n.top && !n.implicit && n.loc.exp.ok && n.name != "" {
			if _, ok := w.typedefs[n.name]; !ok {
				w.typedefs[n.name] = w.newSym(n, index.KindTypedef)
			}
			return
		}
		_, line := w.useLine(n)
		w.typeRefs(o, n.qualType, line)
	case "RecordDecl":
		if w.inFunction() {
			return
		}
		if n.name != "" && n.complete && n.loc.exp.ok {
			if i, ok := w.tags[n.name]; ok {
				n.rec = i
			} else {
				n.rec = w.newSym(n, index.KindStruct)
				w.tags[n.name] = n.rec
			}
		}
	case "EnumDecl":
		if n.top && n.name != "" && n.loc.exp.ok {
			if _, ok := w.tags[n.name]; !ok {
				w.tags[n.name] = w.newSym(n, KindEnum)
			}
		}
	case "FieldDecl":
		if n.rec >= 0 {
			w.fieldRec[n.id] = n.rec
		}
	}
}

func (w *walker) exit(n *node) {
	switch n.kind {
	case "FunctionDecl":
		if n.owner < 0 {
			return
		}
		w.owners = w.owners[:len(w.owners)-1]
		if n.sawBody {
			w.funcDef[n.name] = n.owner
			return
		}
		w.syms[n.owner].Defined = false
		if _, ok := w.funcDecl[n.name]; ok {
			w.aux[n.owner].dead = true
		} else {
			w.funcDecl[n.name] = n.owner
		}
	case "VarDecl":
		if n.owner < 0 {
			return
		}
		w.owners = w.owners[:len(w.owners)-1]
		if !n.top {
			return
		}
		s := &w.syms[n.owner]
		w.aux[n.owner].hasInit = n.hasInner
		if n.storage == "extern" && !n.hasInner {
			s.Defined = false
		}
		cur, ok := w.varDef[n.name]
		switch {
		case !ok:
			w.varDef[n.name] = n.owner
		case !w.syms[cur].Defined && s.Defined, s.Defined && n.hasInner && !w.aux[cur].hasInit:
			w.aux[cur].dead = true
			w.varDef[n.name] = n.owner
		default:
			w.aux[n.owner].dead = true
			if s.Static {
				w.syms[cur].Static = true
			}
		}
	case "DeclRefExpr":
		o := w.owner()
		if o < 0 {
			return
		}
		l, line := w.useLine(n)
		r := pendingRef{owner: o, to: -1, line: line}
		if l.macro {
			if l.exp.macroArg {
				r.macroArg = true
			} else {
				r.macroBody = true
			}
			if f := w.fileOf(l.exp.file); f != nil {
				r.macro = f.token(l.exp.off, l.exp.tok)
			}
		}
		switch n.refKind {
		case "FunctionDecl":
			r.name = n.refName
			switch {
			case !n.callee:
				r.class = ClassFnPtr
			case r.macroBody:
				r.class = ClassMacroCall
			default:
				r.class = ClassCall
			}
		case "VarDecl":
			r.class = ClassGlobal
			if i, ok := w.localVar[n.refID]; ok {
				r.to = i
			} else if name, ok := w.topVar[n.refID]; ok {
				r.name = name
			} else {
				return
			}
		default:
			return
		}
		w.refs = append(w.refs, r)
	case "MemberExpr":
		o := w.owner()
		if i, ok := w.fieldRec[n.memberRef]; ok && o >= 0 {
			_, line := w.useLine(n)
			w.refs = append(w.refs, pendingRef{owner: o, class: ClassType, to: i, line: line})
		}
	}
}

func (w *walker) external(name string) int {
	if i, ok := w.ext[name]; ok {
		return i
	}
	w.syms = append(w.syms, Symbol{Name: name, Kind: index.KindFunc, NameOffset: -1, TU: w.tu.Label})
	w.aux = append(w.aux, symAux{physLen: -1})
	w.ext[name] = len(w.syms) - 1
	return len(w.syms) - 1
}

func (w *walker) macro(name string) int {
	if i, ok := w.macroSym[name]; ok {
		return i
	}
	s := Symbol{Name: name, Kind: index.KindMacro, NameOffset: -1, TU: w.tu.Label}
	a := symAux{physLen: -1}
	if phys, ok := w.mdefs.first[name]; ok {
		pn, pl := w.lm.presumed(phys)
		s.File, s.Line, s.StartLine, s.EndLine, s.Defined = w.tu.Map(pn), pl, pl, pl, true
		l := w.main.line(phys)
		a.physLen = len(l)
		a.col = bytes.Index(l, []byte(name))
	} else {
		var names []string
		for fname := range w.seen {
			if p := w.tu.Map(fname); p != "" && !filepath.IsAbs(p) {
				names = append(names, fname)
			}
		}
		sort.Strings(names)
		for _, fname := range names {
			f := w.otherFile(fname)
			if f == nil {
				continue
			}
			md, ok := w.defsOf[fname]
			if !ok {
				md = scanDefines(f)
				w.defsOf[fname] = md
			}
			if ln, ok := md.first[name]; ok {
				s.File, s.Line, s.StartLine, s.EndLine, s.Defined = w.tu.Map(fname), ln, ln, ln, true
				a.col = bytes.Index(f.line(ln), []byte(name))
				break
			}
		}
	}
	w.syms = append(w.syms, s)
	w.aux = append(w.aux, a)
	w.macroSym[name] = len(w.syms) - 1
	return len(w.syms) - 1
}

func (w *walker) resolve(r pendingRef) int {
	if r.to >= 0 {
		return r.to
	}
	switch r.class {
	case ClassCall, ClassMacroCall, ClassFnPtr:
		if i, ok := w.funcDef[r.name]; ok {
			return i
		}
		if i, ok := w.funcDecl[r.name]; ok {
			return i
		}
		return w.external(r.name)
	case ClassGlobal:
		if i, ok := w.varDef[r.name]; ok {
			return i
		}
	case ClassType:
		if r.tag {
			if i, ok := w.tags[r.name]; ok {
				return i
			}
		} else if i, ok := w.typedefs[r.name]; ok {
			return i
		}
	}
	return -1
}

func (w *walker) finish() *tuResult {
	type ekey struct {
		from, to int
		class    Class
	}
	agg := map[ekey]*Edge{}
	var order []ekey
	add := func(from, to int, class Class, line int, macro string, arg, body bool) {
		if from < 0 || to < 0 || from == to && class == ClassType {
			return
		}
		k := ekey{from, to, class}
		e, ok := agg[k]
		if !ok {
			e = &Edge{From: from, To: to, Class: class, Line: line}
			agg[k] = e
			order = append(order, k)
		}
		e.Count++
		if line > 0 && (e.Line == 0 || line < e.Line) {
			e.Line = line
		}
		if macro != "" && e.Macro == "" {
			e.Macro = macro
		}
		if arg {
			e.MacroArg++
		}
		if body {
			e.MacroBody++
		}
	}
	for _, r := range w.refs {
		if w.aux[r.owner].dead || w.syms[r.owner].Kind == index.KindFunc && !w.syms[r.owner].Defined {
			continue
		}
		add(r.owner, w.resolve(r), r.class, r.line, r.macro, r.macroArg, r.macroBody)
	}
	for _, s := range w.sites {
		if w.aux[s.owner].dead || w.syms[s.owner].Kind == index.KindFunc && !w.syms[s.owner].Defined {
			continue
		}
		c := ClassMacro
		if s.nested {
			c = ClassMacroNested
		}
		add(s.owner, w.macro(s.name), c, s.line, "", false, false)
	}
	for k := range agg {
		if k.class == ClassMacroNested {
			if _, ok := agg[ekey{k.from, k.to, ClassMacro}]; ok {
				delete(agg, k)
			}
		}
	}
	for i := range w.syms {
		if w.syms[i].Kind == index.KindFunc && w.statics[w.syms[i].Name] {
			w.syms[i].Static = true
		}
	}

	remap := make([]int, len(w.syms))
	res := &tuResult{}
	trees := map[string]*srcFile{}
	for i, s := range w.syms {
		if w.aux[i].dead {
			remap[i] = -1
			continue
		}
		remap[i] = len(res.syms)
		if s.File != "" && !filepath.IsAbs(s.File) && !strings.HasPrefix(s.File, "gen/") && s.Line > 0 && s.Name != "" {
			f, ok := trees[s.File]
			if !ok {
				f, _ = readSrcFile(filepath.Join(w.tu.Root, filepath.FromSlash(s.File)))
				trees[s.File] = f
			}
			if f != nil {
				hint := w.aux[i].col
				if pl := w.aux[i].physLen; pl >= 0 {
					hint -= pl - len(f.line(s.Line))
				}
				if off := nameOffset(f, s.Line, s.Name, hint); off >= 0 {
					s.NameOffset = off
					s.ID = index.NewSymbolID(s.File, s.Kind, s.Name, off)
				}
			}
		}
		res.syms = append(res.syms, s)
	}
	for _, k := range order {
		e, ok := agg[k]
		if !ok {
			continue
		}
		e.From, e.To = remap[e.From], remap[e.To]
		if e.From >= 0 && e.To >= 0 {
			res.edges = append(res.edges, *e)
		}
	}
	return res
}
