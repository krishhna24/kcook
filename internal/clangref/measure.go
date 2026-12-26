package clangref

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/index"
)

func SQLiteOptions(src, cacheDir string) Options {
	return Options{Src: src, CacheDir: cacheDir, ExtraTUs: []string{"ext/misc/percentile.c"}, Inactive: true}
}

var prKinds = []index.RefKind{index.RefCall, index.RefIdent, index.RefType, index.RefMacro}

func (r PRReport) Table(label string, samples bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d functions in scope, %d unmapped edges\n", label, r.Scope, r.Unmapped)
	fmt.Fprintf(&b, "  %-6s %9s %9s %7s %7s %8s\n", "kind", "correct", "found", "P", "R", "inactive")
	for _, k := range prKinds {
		p := r.ByKind[k]
		fmt.Fprintf(&b, "  %-6s %4d/%-5d %4d/%-5d %7.3f %7.3f %8d\n", k, p.Correct, p.Other, p.Found, p.Ref, p.Precision, p.Recall, p.Inactive)
	}
	for _, c := range AllClasses {
		p := r.ByClass[c]
		fmt.Fprintf(&b, "  recall %-12s %5d/%-5d %.3f\n", c, p.Found, p.Ref, p.Recall)
	}
	if samples {
		for _, k := range prKinds {
			fmt.Fprintf(&b, "  %s extra: %v\n  %s missed: %v\n", k, r.ByKind[k].Extra, k, r.ByKind[k].Missed)
		}
	}
	return b.String()
}

func (g *Graph) AttributeLocals() *Graph {
	type fileFuncs struct{ starts, ends, idx []int }
	funcs := map[string]*fileFuncs{}
	for i, s := range g.Symbols {
		if s.Kind == index.KindFunc && s.Defined {
			f := funcs[s.File]
			if f == nil {
				f = &fileFuncs{}
				funcs[s.File] = f
			}
			f.starts, f.ends, f.idx = append(f.starts, s.StartLine), append(f.ends, s.EndLine), append(f.idx, i)
		}
	}
	owner := func(s Symbol) int {
		if f := funcs[s.File]; f != nil {
			for k := range f.idx {
				if f.starts[k] <= s.Line && s.Line <= f.ends[k] {
					return f.idx[k]
				}
			}
		}
		return -1
	}
	out := &Graph{Schema: g.Schema, Src: g.Src, Symbols: g.Symbols, Inactive: g.Inactive, TUs: g.TUs}
	for _, e := range g.Edges {
		if s := g.Symbols[e.From]; s.Local {
			if o := owner(s); o >= 0 {
				e.From = o
			}
		}
		out.Edges = append(out.Edges, e)
	}
	return out
}

type IDAgreement struct {
	Agree    int      `json:"agree"`
	Total    int      `json:"total"`
	Disagree []string `json:"first_disagreements,omitempty"`
}

func FunctionIDAgreement(g *Graph, ix *index.Index) IDAgreement {
	var a IDAgreement
	for _, s := range g.Symbols {
		if s.Kind != index.KindFunc || !s.Defined || s.ID == "" || !strings.HasPrefix(s.File, "src/") ||
			!strings.HasSuffix(s.File, ".c") && !strings.HasSuffix(s.File, ".h") {
			continue
		}
		a.Total++
		if _, ok := ix.Symbol(s.ID); ok {
			a.Agree++
		} else if len(a.Disagree) < 50 {
			a.Disagree = append(a.Disagree, fmt.Sprintf("%s:%d %s", s.File, s.Line, s.Name))
		}
	}
	return a
}

type BenchFunc struct {
	SQLName string `json:"sql_name"`
	Func    string `json:"func"`
	File    string `json:"file"`
}

var BenchFuncs = []BenchFunc{
	{"instr", "instrFunc", "src/func.c"},
	{"unhex", "unhexFunc", "src/func.c"},
	{"substr", "substrFunc", "src/func.c"},
	{"sum (step)", "sumStep", "src/func.c"},
	{"json_extract", "jsonExtractFunc", "src/json.c"},
}

type FuncTruth struct {
	BenchFunc
	Line      int      `json:"line"`
	IDs       int      `json:"callees_with_ids"`
	Calls     []string `json:"calls"`
	MacroBody []string `json:"macro_body_calls"`
	MacroArg  []string `json:"macro_arg_calls"`
	Types     []string `json:"types"`
	Globals   []string `json:"globals"`
	Macros    []string `json:"macros"`
}

func (g *Graph) BenchTruth(fns []BenchFunc) ([]FuncTruth, error) {
	var out []FuncTruth
	for _, b := range fns {
		calls, err := g.GroundTruth(b.Func, TruthOptions{File: b.File})
		if err != nil {
			return nil, err
		}
		fn := g.Funcs(b.Func, b.File)[0]
		ft := FuncTruth{BenchFunc: b, Line: g.Symbols[fn].Line, IDs: len(IDs(calls)), Calls: Names(calls)}
		for _, e := range g.Out(fn) {
			if !g.Symbols[e.To].Defined {
				continue
			}
			switch e.Class {
			case ClassMacroCall:
				ft.MacroBody = append(ft.MacroBody, g.Symbols[e.To].Name+"<"+e.Macro+">")
			case ClassCall:
				if e.MacroArg > 0 {
					ft.MacroArg = append(ft.MacroArg, g.Symbols[e.To].Name+"(in "+e.Macro+" arg)")
				}
			}
		}
		deps, _ := g.GroundTruth(b.Func, TruthOptions{File: b.File, Classes: DepClasses})
		byKind := map[index.SymbolKind][]string{}
		for _, d := range deps {
			byKind[d.Kind] = append(byKind[d.Kind], d.Name)
		}
		ft.Types = slices.Concat(byKind[index.KindTypedef], byKind[index.KindStruct])
		ft.Globals, ft.Macros = byKind[index.KindGlobal], byKind[index.KindMacro]
		out = append(out, ft)
	}
	return out, nil
}

func (t FuncTruth) String() string {
	return fmt.Sprintf("%s = %s (%s:%d): %d callees, %d with index IDs\n  calls: %v\n  macro-body calls: %v\n  macro-arg calls: %v\n  types: %v\n  globals: %v\n  macros: %v",
		t.SQLName, t.Func, t.File, t.Line, len(t.Calls), t.IDs, t.Calls, t.MacroBody, t.MacroArg, t.Types, t.Globals, t.Macros)
}

type ResolverReport struct {
	Scoped     PRReport    `json:"scoped"`
	Attributed PRReport    `json:"scoped_locals_attributed"`
	Unscoped   *PRReport   `json:"unscoped,omitempty"`
	IDs        IDAgreement `json:"function_ids_in_src"`
	Truth      []FuncTruth `json:"bench_ground_truth"`
}

func MeasureResolver(scoped, unscoped *index.Index, g *Graph, opt CompareOptions) (*ResolverReport, error) {
	r := &ResolverReport{
		Scoped:     ComparePR(FromIndex(scoped), g, opt),
		Attributed: ComparePR(FromIndex(scoped), g.AttributeLocals(), opt),
		IDs:        FunctionIDAgreement(g, scoped),
	}
	if unscoped != nil {
		u := ComparePR(FromIndex(unscoped), g, opt)
		r.Unscoped = &u
	}
	var err error
	if r.Truth, err = g.BenchTruth(BenchFuncs); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *ResolverReport) Markdown(samples bool) string {
	var b strings.Builder
	b.WriteString("# Resolver precision and recall against clang\n\n```\n")
	b.WriteString(r.Scoped.Table("scoped", samples))
	b.WriteString(r.Attributed.Table("scoped, static-local edges attributed to their function", samples))
	if r.Unscoped != nil {
		b.WriteString(r.Unscoped.Table("unscoped", samples))
	}
	fmt.Fprintf(&b, "```\n\nFunction IDs in src/: %d of %d agree.\n", r.IDs.Agree, r.IDs.Total)
	for _, d := range r.IDs.Disagree {
		fmt.Fprintf(&b, "- %s\n", d)
	}
	b.WriteString("\n## Ground truth of bench functions\n\n```\n")
	for _, t := range r.Truth {
		b.WriteString(t.String() + "\n")
	}
	b.WriteString("```\n")
	return b.String()
}

func (r *ResolverReport) WriteFiles(dir string, samples bool) error {
	js, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "resolver.json"), append(js, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "resolver.md"), []byte(r.Markdown(samples)), 0o644)
}
