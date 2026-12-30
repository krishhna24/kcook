package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/clangref"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/mutate"
	"github.com/krishhna24/kcook/internal/reforacle"
)

type measureOptions struct {
	Src    string
	Suite  string
	Out    string
	Update bool
	Cache  string
}

func (o measureOptions) outDir(name, testdata string) (string, error) {
	if o.Update {
		if testdata == "" {
			return "", fmt.Errorf("measure %s has no checked-in result for --update to rewrite; use --out", name)
		}
		if o.Out != "" {
			return "", errors.New("--update writes to " + testdata + "; do not pass --out with it")
		}
		return testdata, nil
	}
	out := o.Out
	if out == "" {
		out = filepath.Join(".kcook", "measure", name)
	}
	if testdata != "" {
		a, errA := filepath.Abs(out)
		b, errB := filepath.Abs(testdata)
		if errA == nil && errB == nil && a == b {
			return "", fmt.Errorf("--out %s is the checked-in result; pass --update to rewrite it", out)
		}
	}
	return out, nil
}

func (o measureOptions) src() (string, error) {
	abs, err := filepath.Abs(o.Src)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory: clone the target first (git clone --depth 1 --branch version-%s https://github.com/sqlite/sqlite workspace/sqlite)", o.Src, sqliteTarget)
	}
	return abs, nil
}

func measureCmd() *cobra.Command {
	var o measureOptions
	cmd := &cobra.Command{
		Use:   "measure",
		Short: "Re-measure the deterministic parts: resolver P/R, context recall, reference oracle, mutation corpus",
		Long: `Measure re-runs the measurements the README quotes, through the same code
the gated tests use, and writes the result files to --out (default
.kcook/measure/<name>). --update writes to the checked-in file under
testdata/ instead; nothing under testdata/ is touched without it.

  clang     resolver precision/recall against clang's call graph (seconds
            with a warm clang cache, minutes for the first clang build)
  recall    context recall@budget on the masked built-ins (about 40 s)
  oracle    the DuckDB reference oracle over the masked suite (about 20 s)
  mutation  the mutation corpus: remeasure (~6 min), corpus (~10 min) and
            power (~40 min); each is its own subcommand

No LLM is called.`,
		Example: `  kcook measure oracle
  kcook measure recall --update
  kcook measure clang --out /tmp/resolver
  kcook measure mutation power --workers 5`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	f := cmd.PersistentFlags()
	f.StringVar(&o.Src, "src", "workspace/sqlite", "SQLite "+sqliteTarget+" checkout (read only)")
	f.StringVar(&o.Suite, "suite", "testdata/bench/masked.json", "masked bench suite")
	f.StringVar(&o.Out, "out", "", "output directory (default .kcook/measure/<name>)")
	f.BoolVar(&o.Update, "update", false, "rewrite the checked-in result under testdata/ instead of --out")
	f.StringVar(&o.Cache, "clang-cache", ".kcook/clangref", "cache of the clang ground-truth graph")
	cmd.AddCommand(measureClangCmd(&o), measureRecallCmd(&o), measureOracleCmd(&o), measureMutationCmd(&o))
	return cmd
}

func measureClangCmd(o *measureOptions) *cobra.Command {
	var samples int
	cmd := &cobra.Command{
		Use:   "clang",
		Short: "Resolver precision/recall against clang's call graph",
		Long: `Clang indexes the tree twice (TU-scoped and unscoped), builds clang's call
graph of the same tree (internal/clangref, cached in --clang-cache), and
compares the two per edge kind. It also counts the src/ function IDs both
agree on and lists the ground truth of five bench functions. Writes
resolver.json and resolver.md. It needs clang (KCOOK_CLANG or PATH); the
first clang build takes minutes, later ones load the cache in seconds.`,
		Example: `  kcook measure clang
  kcook measure clang --samples 50 --out /tmp/resolver`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, err := o.outDir("clang", "")
			if err != nil {
				return err
			}
			src, err := o.src()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			scoped, err := index.Build(ctx, src, index.Options{})
			if err != nil {
				return err
			}
			unscoped, err := index.Build(ctx, src, index.Options{Unscoped: true})
			if err != nil {
				return err
			}
			opt := clangref.SQLiteOptions(src, o.Cache)
			opt.Log = cmd.ErrOrStderr()
			g, err := clangref.Build(ctx, opt)
			if err != nil {
				return err
			}
			rep, err := clangref.MeasureResolver(scoped, unscoped, g, clangref.CompareOptions{Samples: samples})
			if err != nil {
				return err
			}
			if err := rep.WriteFiles(out, samples > 0); err != nil {
				return err
			}
			p := &printer{w: cmd.OutOrStdout()}
			p.printf("%s%s", rep.Scoped.Table("scoped", false), rep.Unscoped.Table("unscoped", false))
			p.printf("function IDs in src/: %d of %d agree\nwrote %s\n", rep.IDs.Agree, rep.IDs.Total, out)
			return p.err
		},
	}
	cmd.Flags().IntVar(&samples, "samples", 0, "missed and extra edges to list per kind in resolver.md (0 = none; resolver.json keeps this many, or 20)")
	return cmd
}

func measureRecallCmd(o *measureOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "recall",
		Short: "Context recall@budget of every retrieval strategy on the masked built-ins",
		Long: `Recall indexes the tree, builds clang's ground truth (cached in
--clang-cache), and for every masked built-in of --suite measures how much
of the masked function's real dependencies each context strategy keeps at
several token budgets. Writes recall.json and recall.md (checked in under
testdata/characterize). Takes about 40 s with a warm clang cache.`,
		Example: `  kcook measure recall
  kcook measure recall --update`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, err := o.outDir("recall", filepath.Join("testdata", "characterize"))
			if err != nil {
				return err
			}
			src, err := o.src()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			ix, err := index.Build(ctx, src, index.Options{})
			if err != nil {
				return err
			}
			regs, err := sqlite.Adapter{}.Registrations(ix)
			if err != nil {
				return err
			}
			opt := clangref.SQLiteOptions(src, o.Cache)
			opt.Log = cmd.ErrOrStderr()
			g, err := clangref.Build(ctx, opt)
			if err != nil {
				return err
			}
			res, err := characterize.MeasureRecall(characterize.RecallInput{
				Index: ix, Registrations: regs, Graph: g, Source: characterize.NewDirSource(src),
				Suite: o.Suite, Logf: logTo(cmd.ErrOrStderr()),
			})
			if err != nil {
				return err
			}
			if err := res.WriteFiles(out); err != nil {
				return err
			}
			p := &printer{w: cmd.OutOrStdout()}
			p.printf("mean recall (unlimited, 2k, 4k, 8k, 16k tokens) over %d tasks:\n", len(res.Tasks))
			for _, s := range res.Summary {
				p.printf("  %-14s %v\n", s.Strategy, s.MeanRecall)
			}
			p.printf("wrote %s\n", out)
			if p.err != nil {
				return p.err
			}
			return problems(cmd.ErrOrStderr(), res.Leaks)
		},
	}
}

func measureOracleCmd(o *measureOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "oracle",
		Short: "Run the DuckDB reference oracle over every case of the masked suite",
		Long: `Oracle runs every bench case of --suite on the 3.55.0 sqlite3 shell and on
DuckDB through testdata/reforacle/mapping.json, and reports agreement,
allowlisted and unexplained disagreements, and a naive no-mapping baseline.
Writes measurement.json and measurement.md (checked in under
testdata/reforacle). Needs the DuckDB CLI (KCOOK_DUCKDB_BIN or
.kcook/tools/duckdb) and the sqlite3 shell (KCOOK_SQLITE_BIN or
.kcook/bench-oracle/sqlite3); 'kcook doctor' says how to get them. Takes
about 20 s.`,
		Example: `  kcook measure oracle
  kcook measure oracle --update`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, err := o.outDir("oracle", filepath.Join("testdata", "reforacle"))
			if err != nil {
				return err
			}
			root, err := filepath.Abs(".")
			if err != nil {
				return err
			}
			orc, err := reforacle.LocalOracle(root)
			if err != nil {
				return err
			}
			r, err := reforacle.MeasureSuite(cmd.Context(), orc, o.Suite)
			if err != nil {
				return err
			}
			if err := r.WriteFiles(out); err != nil {
				return err
			}
			p := &printer{w: cmd.OutOrStdout()}
			p.printf("%s %s vs SQLite %s: %d of %d cases comparable, %d disagree before the allowlist (%.1f%%), %d unexplained (%.1f%%)\n",
				r.Engine, r.EngineVersion, r.SQLiteVersion, r.Total.Comparable(), r.Total.Cases,
				r.Total.Allowlisted+r.Total.Unexplained, 100*r.FalsePositiveRaw, r.Total.Unexplained, 100*r.FalsePositive)
			p.printf("wrote %s\n", out)
			if p.err != nil {
				return p.err
			}
			return problems(cmd.ErrOrStderr(), r.Problems())
		},
	}
}

type mutationOptions struct {
	Work     string
	KeepWork bool
	Workers  int
	Budget   time.Duration
	Tasks    []string
	IDs      []string
}

func measureMutationCmd(o *measureOptions) *cobra.Command {
	var m mutationOptions
	cmd := &cobra.Command{
		Use:   "mutation",
		Short: "Mutation corpus measures: remeasure (~6 min), corpus (~10 min), power (~40 min)",
		Long: `Mutation runs one of the long mutation measures; each builds SQLite once
per mutant, so pick one explicitly. Times are on 12 cores.

  remeasure  re-run the current bench cases on every corpus mutant and
             compare the kill rate with corpus.json (~6 min); writes
             remeasure.json and remeasure.md (not checked in)
  corpus     regenerate the mutant corpus from --src: corpus.json and
             diffs/ (~10 min; --update rewrites testdata/mutate)
  power      measure every oracle's kill rate on the survivors and a sample
             of killed mutants (~40 min, needs DuckDB): power.json and
             power.md (--update rewrites testdata/mutate)

Builds go to --work (default: a temporary directory, removed afterwards).`,
		Example: `  kcook measure mutation remeasure
  kcook measure mutation corpus --tasks masked-abs,masked-hex --out /tmp/corpus
  kcook measure mutation power --workers 5 --update`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	f := cmd.PersistentFlags()
	f.StringVar(&m.Work, "work", "", "overlays and builds (default: a temporary directory)")
	f.BoolVar(&m.KeepWork, "keep-work", false, "keep --work after the run")
	f.IntVar(&m.Workers, "workers", 0, "parallel mutant builds (0 = half the CPUs, at most 4; power: at most 5)")
	f.DurationVar(&m.Budget, "budget", 0, "abort the run after this long (0 = 30m; power: 75m)")
	cmd.AddCommand(mutationRemeasureCmd(o, &m), mutationCorpusCmd(o, &m), mutationPowerCmd(o, &m))
	return cmd
}

const mutateCorpus = "testdata/mutate"

func (m mutationOptions) workDir() (string, func() error, error) {
	if m.Work != "" {
		if err := os.MkdirAll(m.Work, 0o755); err != nil {
			return "", nil, err
		}
		return m.Work, func() error { return nil }, nil
	}
	dir, err := os.MkdirTemp("", "kcook-measure-")
	if err != nil {
		return "", nil, err
	}
	if m.KeepWork {
		return dir, func() error { return nil }, nil
	}
	return dir, func() error { return os.RemoveAll(dir) }, nil
}

func mutationRemeasureCmd(o *measureOptions, m *mutationOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "remeasure",
		Short: "Re-run the bench cases on every corpus mutant (~6 min)",
		Long: `Remeasure applies every mutant of testdata/mutate/corpus.json to --src,
builds it, runs the current bench cases of --suite, and compares the kill
rate with the one recorded in the corpus. Takes about 6 minutes on 12
cores. Writes remeasure.json and remeasure.md to --out.`,
		Example: `  kcook measure mutation remeasure --out /tmp/remeasure`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			out, err := o.outDir("remeasure", "")
			if err != nil {
				return err
			}
			src, err := o.src()
			if err != nil {
				return err
			}
			tasks, err := mutate.LoadTasks(o.Suite, mutate.DefaultTasks)
			if err != nil {
				return err
			}
			work, done, err := m.workDir()
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, done()) }()
			cfg := mutate.Config{Src: src, WorkDir: work, Workers: m.Workers, Budget: m.Budget, Logf: logTo(cmd.ErrOrStderr())}
			rep, err := mutate.Remeasure(cmd.Context(), cfg, mutateCorpus, tasks)
			if err != nil {
				return err
			}
			if err := rep.WriteFiles(out); err != nil {
				return err
			}
			p := &printer{w: cmd.OutOrStdout()}
			p.printf("%d compiling mutants: %d killed before, %d now (score %.3f -> %.3f); %d newly killed, %d no longer killed\nwrote %s\n",
				rep.Compiling, rep.KilledBefore, rep.KilledAfter, rep.ScoreBefore, rep.ScoreAfter, len(rep.NewlyKilled), len(rep.NoLongerKilled), out)
			if p.err != nil {
				return p.err
			}
			return problems(cmd.ErrOrStderr(), rep.Problems())
		},
	}
}

func mutationCorpusCmd(o *measureOptions, m *mutationOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "corpus",
		Short: "Regenerate the mutant corpus from the source tree (~10 min)",
		Long: `Corpus generates the mutants of every masked callback in --src, builds
each one, runs the bench cases of --suite, and writes corpus.json and
diffs/ to --out (--update: testdata/mutate). Generation is deterministic;
with an unchanged tree and suite the result matches the checked-in corpus.
Takes about 10 minutes on 12 cores; --tasks limits it for trial runs.`,
		Example: `  kcook measure mutation corpus --out /tmp/corpus
  kcook measure mutation corpus --tasks masked-abs,masked-hex --out /tmp/corpus`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			out, err := o.outDir("corpus", mutateCorpus)
			if err != nil {
				return err
			}
			src, err := o.src()
			if err != nil {
				return err
			}
			ids := mutate.DefaultTasks
			if len(m.Tasks) > 0 {
				ids = m.Tasks
			}
			work, done, err := m.workDir()
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, done()) }()
			start := time.Now()
			cfg := mutate.Config{Src: src, WorkDir: work, Workers: m.Workers, Budget: m.Budget, Logf: logTo(cmd.ErrOrStderr())}
			c, p, err := mutate.Rebuild(cmd.Context(), cfg, o.Suite, ids, out)
			if err != nil {
				return err
			}
			pr := &printer{w: cmd.OutOrStdout()}
			pr.printf("%d mutants built in %s\n%s\nwrote %s\n", len(p.Mutants), time.Since(start).Round(time.Second), c.Table(), out)
			return pr.err
		},
	}
	cmd.Flags().StringSliceVar(&m.Tasks, "tasks", nil, "only these task ids, comma-separated (default: every mutated task)")
	return cmd
}

func mutationPowerCmd(o *measureOptions, m *mutationOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "power",
		Short: "Measure every oracle's kill rate on corpus mutants (~40 min, needs DuckDB)",
		Long: `Power builds every surviving mutant of testdata/mutate/corpus.json and a
seeded sample of 60 killed ones, and runs each oracle (bench cases,
boundary sweep, consistency, reference oracle) on them. Writes power.json
and power.md to --out (--update: testdata/mutate). Takes about 40 minutes
with 5 workers on 12 cores, and needs the DuckDB CLI (KCOOK_DUCKDB_BIN or
.kcook/tools/duckdb).`,
		Example: `  kcook measure mutation power --workers 5 --out /tmp/power
  kcook measure mutation power --ids abs.OBO.201.35.p --out /tmp/power`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			out, err := o.outDir("power", mutateCorpus)
			if err != nil {
				return err
			}
			src, err := o.src()
			if err != nil {
				return err
			}
			root, err := filepath.Abs(".")
			if err != nil {
				return err
			}
			duck, ok := reforacle.DuckDBBin(root)
			if !ok {
				return fmt.Errorf("DuckDB CLI not found at %s (set KCOOK_DUCKDB_BIN)", duck)
			}
			work, done, err := m.workDir()
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, done()) }()
			if err := os.Setenv("KCOOK_CACHE_DIR", filepath.Join(work, "cache")); err != nil {
				return err
			}
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			start := time.Now()
			rep, err := mutate.Power(cmd.Context(), mutate.PowerConfig{
				Src: src, WorkDir: work, CorpusDir: mutateCorpus, Suite: o.Suite, DuckDB: duck,
				Mapping: filepath.Join("testdata", "reforacle", "mapping.json"), Seed: 1, Sample: 60,
				IDs: m.IDs, Workers: m.Workers, Budget: m.Budget, Logf: logTo(cmd.ErrOrStderr()),
			})
			if err != nil {
				return err
			}
			if err := mutate.WritePower(out, rep); err != nil {
				return err
			}
			p := &printer{w: cmd.OutOrStdout()}
			p.printf("%d mutants in %s\nwrote %s\n", len(rep.Mutants), time.Since(start).Round(time.Second), out)
			if p.err != nil {
				return p.err
			}
			return problems(cmd.ErrOrStderr(), rep.Problems())
		},
	}
	cmd.Flags().StringSliceVar(&m.IDs, "ids", nil, "only these mutant ids, comma-separated (default: survivors and the killed sample)")
	return cmd
}

func logTo(w io.Writer) func(string, ...any) {
	return func(format string, args ...any) {
		notef(w, format, args...)
		if !strings.HasSuffix(format, "\n") {
			notef(w, "\n")
		}
	}
}

func problems(w io.Writer, list []string) error {
	for _, p := range list {
		notef(w, "problem: %s\n", p)
	}
	if len(list) > 0 {
		return fmt.Errorf("%d problem(s) (see above)", len(list))
	}
	return nil
}
