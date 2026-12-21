package index

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
)

type Options struct {
	Scan        ScanOptions
	Workers     int
	IncludeDirs []string
	Unscoped    bool
}

type Index struct {
	Root        string
	Files       []File
	Symbols     []Symbol
	Refs        []Ref
	Edges       []Edge
	Unresolved  []Ref
	ParseErrors map[string]int
	Problems    []Problem
	Graph       *Graph
	Includes    *IncludeGraph

	byName map[string][]int
	byID   map[SymbolID]int
}

type fileResult struct {
	file    File
	symbols []Symbol
	refs    []Ref
	incs    []Include
	errs    int
	problem *Problem
}

func Build(ctx context.Context, root string, opts Options) (*Index, error) {
	files, err := Scan(ctx, root, opts.Scan)
	if err != nil {
		return nil, err
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}

	jobs := make(chan File)
	results := make(chan fileResult)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			p, err := NewParser()
			if err != nil {
				for f := range jobs {
					results <- fileResult{file: f, problem: &Problem{f.Path, err.Error()}}
				}
				return
			}
			defer p.Close()
			for f := range jobs {
				results <- indexFile(root, p, f)
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, f := range files {
			select {
			case jobs <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	ix := &Index{Root: root, Files: files, ParseErrors: map[string]int{}}
	includes := map[string][]Include{}
	for r := range results {
		if r.problem != nil {
			ix.Problems = append(ix.Problems, *r.problem)
			continue
		}
		ix.Symbols = append(ix.Symbols, r.symbols...)
		ix.Refs = append(ix.Refs, r.refs...)
		includes[r.file.Path] = r.incs
		ix.ParseErrors[r.file.Path] = r.errs
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sort.Slice(ix.Symbols, func(i, j int) bool {
		a, b := ix.Symbols[i], ix.Symbols[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.Kind < b.Kind
	})
	sort.Slice(ix.Problems, func(i, j int) bool { return ix.Problems[i].Path < ix.Problems[j].Path })
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	ix.Includes = BuildIncludeGraph(paths, includes, opts.IncludeDirs)
	if opts.Unscoped {
		ix.Edges, ix.Unresolved = Resolve(ix.Symbols, ix.Refs)
	} else {
		ix.Edges, ix.Unresolved = ResolveScoped(ix.Symbols, ix.Refs, ix.Includes)
	}
	ix.Graph = NewGraph(ix.Edges)
	ix.buildLookups()
	return ix, nil
}

func indexFile(root string, p *Parser, f File) fileResult {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
	if err != nil {
		return fileResult{file: f, problem: &Problem{f.Path, err.Error()}}
	}
	pf, err := p.Parse(f, src)
	if err != nil {
		return fileResult{file: f, problem: &Problem{f.Path, err.Error()}}
	}
	defer pf.Close()
	syms, refs, err := Extract(pf, ScanGuards(src))
	if err != nil {
		return fileResult{file: f, problem: &Problem{f.Path, "extract: " + err.Error()}}
	}
	return fileResult{file: f, symbols: syms, refs: refs, incs: ScanIncludes(src), errs: pf.ErrorCount}
}

func NewFromParts(root string, files []File, syms []Symbol, edges []Edge, parseErrors map[string]int) *Index {
	ix := &Index{Root: root, Files: files, Symbols: syms, Edges: edges, ParseErrors: parseErrors, Graph: NewGraph(edges)}
	ix.buildLookups()
	return ix
}

func (ix *Index) buildLookups() {
	ix.byName = make(map[string][]int, len(ix.Symbols))
	ix.byID = make(map[SymbolID]int, len(ix.Symbols))
	for i, s := range ix.Symbols {
		ix.byName[s.Name] = append(ix.byName[s.Name], i)
		ix.byID[s.ID] = i
	}
}

func (ix *Index) Lookup(name string) []Symbol {
	out := make([]Symbol, 0, len(ix.byName[name]))
	for _, i := range ix.byName[name] {
		out = append(out, ix.Symbols[i])
	}
	return out
}

func (ix *Index) Symbol(id SymbolID) (Symbol, bool) {
	i, ok := ix.byID[id]
	if !ok {
		return Symbol{}, false
	}
	return ix.Symbols[i], true
}

type Stats struct {
	Files, CFiles, HFiles, Lines int
	ByKind                       map[SymbolKind]int
	UniqueFuncNames              int
	Edges, Unresolved            int
	FilesWithParseErrors         int
	ParseErrorNodes              int
	Problems                     int
}

func (ix *Index) Stats() Stats {
	st := Stats{
		Files:      len(ix.Files),
		ByKind:     map[SymbolKind]int{},
		Edges:      len(ix.Edges),
		Unresolved: len(ix.Unresolved),
		Problems:   len(ix.Problems),
	}
	for _, f := range ix.Files {
		st.Lines += f.Lines
		switch filepath.Ext(f.Path) {
		case ".c":
			st.CFiles++
		case ".h":
			st.HFiles++
		}
	}
	names := map[string]bool{}
	for _, s := range ix.Symbols {
		st.ByKind[s.Kind]++
		if s.Kind == KindFunc {
			names[s.Name] = true
		}
	}
	st.UniqueFuncNames = len(names)
	for _, n := range ix.ParseErrors {
		if n > 0 {
			st.FilesWithParseErrors++
			st.ParseErrorNodes += n
		}
	}
	return st
}
