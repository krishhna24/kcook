package clangref

import (
	"bufio"
	"compress/gzip"
	"encoding/gob"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/index"
)

const schemaVersion = 3

const KindEnum index.SymbolKind = "enum"

type Class string

const (
	ClassCall        Class = "call"
	ClassMacroCall   Class = "macro-call"
	ClassFnPtr       Class = "fnptr"
	ClassGlobal      Class = "global"
	ClassType        Class = "type"
	ClassMacro       Class = "macro"
	ClassMacroNested Class = "macro-nested"
)

var AllClasses = []Class{ClassCall, ClassMacroCall, ClassFnPtr, ClassGlobal, ClassType, ClassMacro, ClassMacroNested}

func (c Class) Kind() index.RefKind {
	switch c {
	case ClassCall, ClassMacroCall:
		return index.RefCall
	case ClassType:
		return index.RefType
	case ClassMacro, ClassMacroNested:
		return index.RefMacro
	}
	return index.RefIdent
}

type Symbol struct {
	ID         index.SymbolID
	Name       string
	Kind       index.SymbolKind
	File       string
	Line       int
	StartLine  int
	EndLine    int
	NameOffset int
	Static     bool
	Defined    bool
	Local      bool
	TU         string
}

func (s Symbol) Key() string { return fmt.Sprintf("%s@%s:%d", s.Name, s.File, s.Line) }

func (s Symbol) InTree() bool {
	return s.File != "" && !strings.HasPrefix(s.File, "gen/") && !strings.HasPrefix(s.File, "/")
}

type Edge struct {
	From, To  int
	Class     Class
	Line      int
	Macro     string
	Count     int
	MacroArg  int
	MacroBody int
}

func (e Edge) Kind() index.RefKind { return e.Class.Kind() }

type Range struct{ Start, End int }

type Stats struct {
	ASTBytes      int64
	Generate      time.Duration
	Clang         time.Duration
	Inactive      time.Duration
	Functions     int
	Protos        int
	Globals       int
	Types         int
	Macros        int
	Edges         int
	EdgesByClass  map[Class]int
	FromCache     bool
	CacheLoadTime time.Duration
}

type Graph struct {
	Schema   int
	Src      string
	Clang    string
	Flags    []string
	TUs      []string
	Symbols  []Symbol
	Edges    []Edge
	Inactive map[string][]Range
	Stats    Stats

	byName map[string][]int
	out    map[int][]int
}

func (g *Graph) index() {
	g.byName = map[string][]int{}
	g.out = map[int][]int{}
	for i, s := range g.Symbols {
		g.byName[s.Name] = append(g.byName[s.Name], i)
	}
	for i, e := range g.Edges {
		g.out[e.From] = append(g.out[e.From], i)
	}
}

func (g *Graph) Lookup(name string) []Symbol {
	var out []Symbol
	for _, i := range g.byName[name] {
		out = append(out, g.Symbols[i])
	}
	return out
}

func (g *Graph) Funcs(name, file string) []int {
	var out []int
	for _, i := range g.byName[name] {
		s := g.Symbols[i]
		if s.Kind == index.KindFunc && s.Defined && (file == "" || s.File == file) {
			out = append(out, i)
		}
	}
	return out
}

func (g *Graph) Out(i int) []Edge {
	var out []Edge
	for _, ei := range g.out[i] {
		out = append(out, g.Edges[ei])
	}
	return out
}

func (g *Graph) IsInactive(file string, line int) (inactive, known bool) {
	rs, ok := g.Inactive[file]
	if !ok {
		return false, false
	}
	i := sort.Search(len(rs), func(i int) bool { return rs[i].End >= line })
	return i < len(rs) && rs[i].Start <= line, true
}

var CallClasses = []Class{ClassCall, ClassMacroCall}

var DepClasses = []Class{ClassCall, ClassMacroCall, ClassFnPtr, ClassGlobal, ClassType, ClassMacro}

type TruthOptions struct {
	File            string
	Classes         []Class
	IncludeExternal bool
}

func (g *Graph) GroundTruth(fn string, opt TruthOptions) ([]Symbol, error) {
	defs := g.Funcs(fn, opt.File)
	switch {
	case len(defs) == 0:
		return nil, fmt.Errorf("clangref: no definition of %s%s", fn, inFile(opt.File))
	case len(defs) > 1:
		var where []string
		for _, i := range defs {
			where = append(where, g.Symbols[i].Key())
		}
		return nil, fmt.Errorf("clangref: %s is ambiguous (%s); set TruthOptions.File", fn, strings.Join(where, ", "))
	}
	classes := opt.Classes
	if classes == nil {
		classes = CallClasses
	}
	want := map[Class]bool{}
	for _, c := range classes {
		want[c] = true
	}
	seen := map[int]bool{defs[0]: true}
	var out []Symbol
	for _, e := range g.Out(defs[0]) {
		if !want[e.Class] || seen[e.To] {
			continue
		}
		t := g.Symbols[e.To]
		if !opt.IncludeExternal && !t.Defined {
			continue
		}
		seen[e.To] = true
		out = append(out, t)
	}
	sortSymbols(out)
	return out, nil
}

func IDs(syms []Symbol) []index.SymbolID {
	var out []index.SymbolID
	for _, s := range syms {
		if s.ID != "" {
			out = append(out, s.ID)
		}
	}
	return out
}

func Names(syms []Symbol) []string {
	out := make([]string, len(syms))
	for i, s := range syms {
		out[i] = s.Name
	}
	return out
}

func sortSymbols(s []Symbol) {
	sort.Slice(s, func(i, j int) bool {
		if s[i].File != s[j].File {
			return s[i].File < s[j].File
		}
		if s[i].Line != s[j].Line {
			return s[i].Line < s[j].Line
		}
		return s[i].Name < s[j].Name
	})
}

func inFile(f string) string {
	if f == "" {
		return ""
	}
	return " in " + f
}

func (g *Graph) computeStats() {
	g.Stats.EdgesByClass = map[Class]int{}
	g.Stats.Functions, g.Stats.Protos, g.Stats.Globals, g.Stats.Types, g.Stats.Macros = 0, 0, 0, 0, 0
	for _, s := range g.Symbols {
		switch s.Kind {
		case index.KindFunc:
			if s.Defined {
				g.Stats.Functions++
			} else {
				g.Stats.Protos++
			}
		case index.KindGlobal:
			g.Stats.Globals++
		case index.KindMacro:
			g.Stats.Macros++
		default:
			g.Stats.Types++
		}
	}
	for _, e := range g.Edges {
		g.Stats.EdgesByClass[e.Class]++
	}
	g.Stats.Edges = len(g.Edges)
}

func (g *Graph) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".graph-*")
	if err != nil {
		return err
	}
	err = writeGzipGob(tmp, g)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

func writeGzipGob(w io.Writer, v any) error {
	bw := bufio.NewWriter(w)
	zw, _ := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	if err := gob.NewEncoder(zw).Encode(v); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

func Load(path string) (*Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	var g Graph
	if err := gob.NewDecoder(zr).Decode(&g); err != nil {
		return nil, err
	}
	if g.Schema != schemaVersion {
		return nil, fmt.Errorf("clangref: cache schema %d, want %d", g.Schema, schemaVersion)
	}
	g.index()
	return &g, nil
}
