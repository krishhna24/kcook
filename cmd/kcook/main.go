package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/store"
)

func main() {
	if err := execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func execute() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return rootCmd().ExecuteContext(ctx)
}

var adapters = map[string]engine.Adapter{"sqlite": sqlite.Adapter{}}

func rootCmd() *cobra.Command {
	var dbPath string
	root := &cobra.Command{
		Use:   "kcook",
		Short: "Repository-aware synthesis of native database functions",
		Long: `kcook writes native built-in functions for a database engine from its own
source tree (target: SQLite ` + sqliteTarget + `, kept at workspace/sqlite).

The stages, in order: index (M1) → characterize (M2) → plan (M3) → run
(synthesize, validate, repair, report). kcook never writes to the
repository it analyzes, and never calls a paid API unless you pass
--provider anthropic with an explicit --budget-usd and no --replay.

Start with 'kcook doctor': it says what is installed and how to fix
what is not. 'make demo' runs the whole pipeline with scripted replies.`,
		Example: `  kcook doctor
  kcook index workspace/sqlite
  kcook characterize --task testdata/tasks/instr.yaml
  kcook plan --task testdata/tasks/instr.yaml --n 1 --approve --script testdata/demo/instr.plan.yaml
  kcook run --task testdata/tasks/instr.yaml --script testdata/demo/instr.run.yaml`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&dbPath, "db", ".kcook/kcook.db", "kcook database: the index, sessions and memory (reports go next to it)")
	root.AddCommand(
		indexCmd(&dbPath),
		inspectCmd(&dbPath),
		characterizeCmd(&dbPath),
		planCmd(&dbPath),
		runCmd(&dbPath),
		benchCmd(),
		measureCmd(),
		doctorCmd(&dbPath),
		versionCmd(),
	)
	return root
}

func indexCmd(dbPath *string) *cobra.Command {
	var engineName string
	var workers int
	var includeDirs []string
	var unscoped bool
	var report bool
	cmd := &cobra.Command{
		Use:   "index <repo-root>",
		Short: "Scan, parse and index a database source tree (M1)",
		Long: `Index scans and parses every C file of the tree with tree-sitter, extracts
symbols and references, resolves them with translation-unit scoping, finds
the engine's function registrations, and saves it all to --db. The tree is
only read. Every later command (characterize, plan, inspect) reads this
index; kcook run and kcook bench index their own private snapshots.`,
		Example: `  git clone --depth 1 --branch version-3.55.0 https://github.com/sqlite/sqlite workspace/sqlite
  kcook index workspace/sqlite --report`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			ad, ok := adapters[engineName]
			if !ok {
				return fmt.Errorf("unknown engine %q (supported: sqlite)", engineName)
			}
			root, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
				return fmt.Errorf("%s is not a directory: clone the target first (git clone --depth 1 --branch version-3.55.0 https://github.com/sqlite/sqlite workspace/sqlite)", args[0])
			}
			ctx := cmd.Context()
			start := time.Now()
			ix, err := index.Build(ctx, root, index.Options{
				Workers: workers, Scan: index.ScanOptions{Workers: workers},
				IncludeDirs: includeDirs, Unscoped: unscoped,
			})
			if err != nil {
				return err
			}
			built := time.Since(start)
			regs, err := ad.Registrations(ix)
			if err != nil {
				return fmt.Errorf("%s registrations: %w", ad.Name(), err)
			}
			if err := os.MkdirAll(filepath.Dir(*dbPath), 0o755); err != nil {
				return err
			}
			s, err := store.Open(ctx, *dbPath)
			if err != nil {
				return err
			}
			defer closeInto(&err, s)
			if err := s.SaveIndex(ctx, ad.Name(), ix, regs); err != nil {
				return fmt.Errorf("save index: %w", err)
			}
			p := &printer{w: cmd.OutOrStdout()}
			st := ix.Stats()
			p.printf("indexed %s in %v: %d files, %d symbols, %d edges, %d registrations → %s\n",
				root, built.Round(time.Millisecond), st.Files, len(ix.Symbols), st.Edges, len(regs), *dbPath)
			if report {
				writeReport(p, ix, regs)
			}
			return p.err
		},
	}
	cmd.Flags().StringVar(&engineName, "engine", "sqlite", "database engine adapter")
	cmd.Flags().IntVar(&workers, "workers", 0, "worker goroutines (0 = number of CPUs)")
	cmd.Flags().StringSliceVar(&includeDirs, "include-dir", nil, "tree-relative #include search directory, like -I (repeatable; optional, see index.IncludeGraph)")
	cmd.Flags().BoolVar(&unscoped, "unscoped", false, "resolve without translation-unit scoping (the original M1 resolver)")
	cmd.Flags().BoolVar(&report, "report", false, "print a repository characterization report")
	return cmd
}

func writeReport(p *printer, ix *index.Index, regs []engine.Registration) {
	st := ix.Stats()
	p.printf("\n## Repository characterization\n\n")
	p.printf("| metric | value |\n|---|---|\n")
	p.printf("| files (.c / .h) | %d (%d / %d) |\n| lines | %d |\n", st.Files, st.CFiles, st.HFiles, st.Lines)
	kinds := []index.SymbolKind{index.KindFunc, index.KindProto, index.KindMacro, index.KindStruct, index.KindTypedef, index.KindGlobal}
	for _, k := range kinds {
		p.printf("| %s symbols | %d |\n", k, st.ByKind[k])
	}
	p.printf("| unique function names | %d |\n| resolved edges | %d |\n| unresolved refs | %d |\n", st.UniqueFuncNames, st.Edges, st.Unresolved)
	p.printf("| files with parse-error nodes | %d (%d nodes) |\n| problems | %d |\n", st.FilesWithParseErrors, st.ParseErrorNodes, st.Problems)

	byTable := map[string]int{}
	byMacro := map[string]int{}
	for _, r := range regs {
		byTable[r.File+" "+r.Table]++
		byMacro[r.Macro]++
	}
	p.printf("\n### Function registration tables\n\n| file / table | rows |\n|---|---|\n")
	for _, k := range slices.Sorted(maps.Keys(byTable)) {
		p.printf("| %s | %d |\n", k, byTable[k])
	}
	p.printf("\n### Registration macros\n\n| macro | rows |\n|---|---|\n")
	for _, k := range slices.Sorted(maps.Keys(byMacro)) {
		p.printf("| %s | %d |\n", k, byMacro[k])
	}
	for _, pr := range ix.Problems {
		p.printf("\nproblem: %s: %s", pr.Path, pr.Message)
	}
	p.printf("\n")
}

func inspectCmd(dbPath *string) *cobra.Command {
	var hops int
	cmd := &cobra.Command{
		Use:   "inspect <sql-function-or-symbol>",
		Short: "Show a function's registration, definition and dependency neighborhood (M1)",
		Long: `Inspect looks a name up in the stored index: as a registered SQL function it
prints the registration row and its callbacks; as a C symbol it prints the
definition. For each function it prints the --hops dependency neighborhood
and its callers.`,
		Example: `  kcook inspect instr --hops 2
  kcook inspect sqlite3_value_text --hops 1`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			s, l, err := openIndex(cmd.Context(), *dbPath)
			if err != nil {
				return err
			}
			defer closeInto(&err, s)
			return inspect(cmd.OutOrStdout(), l, args[0], hops)
		},
	}
	cmd.Flags().IntVar(&hops, "hops", 2, "dependency hops to show")
	return cmd
}

func inspect(w io.Writer, l *store.Loaded, name string, hops int) error {
	p := &printer{w: w}
	ix := l.Index
	var targets []string
	regFile := map[string]string{}
	found := false
	for _, r := range l.Registrations {
		if r.SQLName != name && r.Primary() != name {
			continue
		}
		found = true
		p.printf("registration  %s(%s)  %s:%d  in %s\n", r.Macro, strings.Join(r.Args, ", "), r.File, r.Line, r.Table)
		p.printf("  sql name=%s nArg=%s callbacks=%v", r.SQLName, r.NArgRaw, r.Callbacks)
		if r.Derived {
			p.printf(" (derived by token pasting)")
		}
		if len(r.Guards) > 0 {
			p.printf(" guards=%q", r.Guards)
		}
		p.printf("\n")
		for _, role := range []string{"xFunc", "xStep", "xFinal", "xValue", "xInverse"} {
			if cb := r.Callbacks[role]; cb != "" && !slices.Contains(targets, cb) {
				targets = append(targets, cb)
				regFile[cb] = r.File
			}
		}
	}
	if !found {
		targets = []string{name}
	}

	for _, t := range targets {
		defs := ix.Lookup(t)
		if f, ok := regFile[t]; ok {
			var same []index.Symbol
			for _, d := range defs {
				if d.File == f && d.Kind == index.KindFunc {
					same = append(same, d)
				}
			}
			if len(same) > 0 {
				defs = same
			}
		}
		if len(defs) == 0 {
			p.printf("\n%s: no symbol in the index\n", t)
			continue
		}
		found = true
		for _, d := range defs {
			p.printf("\n%s %s  %s:%d-%d", d.Kind, d.Name, d.File, d.StartLine, d.EndLine)
			if len(d.Guards) > 0 {
				p.printf("  guards=%q", d.Guards)
			}
			p.printf("\n")
			if d.Signature != "" {
				p.printf("  %s\n", d.Signature)
			}
			if d.Kind != index.KindFunc {
				continue
			}
			sg := ix.Graph.Neighborhood(d.ID, hops, index.Out)
			printNeighborhood(p, ix, sg)
			var callers []string
			for _, e := range ix.Graph.In(d.ID) {
				if s, ok := ix.Symbol(e.From); ok {
					callers = append(callers, fmt.Sprintf("%s (%s:%d, %s)", s.Name, s.File, s.StartLine, e.Kind))
				}
			}
			if len(callers) > 0 {
				p.printf("  used by: %s\n", strings.Join(callers, ", "))
			}
		}
	}
	if !found {
		return fmt.Errorf("%q is neither a registered SQL function nor an indexed symbol", name)
	}
	return p.err
}

func printNeighborhood(p *printer, ix *index.Index, sg index.Subgraph) {
	byDist := map[int][]string{}
	maxD := 0
	for id, d := range sg.Dist {
		if d == 0 {
			continue
		}
		s, ok := ix.Symbol(id)
		if !ok {
			continue
		}
		byDist[d] = append(byDist[d], fmt.Sprintf("%s[%s %s]", s.Name, s.Kind, filepath.Base(s.File)))
		maxD = max(maxD, d)
	}
	for d := 1; d <= maxD; d++ {
		slices.Sort(byDist[d])
		p.printf("  hop %d (%d): %s\n", d, len(byDist[d]), strings.Join(byDist[d], ", "))
	}
}

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func notef(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

func closeInto(err *error, c io.Closer) { *err = errors.Join(*err, c.Close()) }
