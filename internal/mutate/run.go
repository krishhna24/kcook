package mutate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/validate"
)

type Config struct {
	Src         string
	WorkDir     string
	Workers     int
	Jobs        int
	CaseTimeout time.Duration
	Budget      time.Duration
	NoTCE       bool
	Logf        func(format string, args ...any)
}

type Verdict string

const (
	Killed   Verdict = "killed"
	Survived Verdict = "survived"
)

type Result struct {
	Compiles     bool
	CompileStage string
	CompileError string
	Bench        Verdict
	KilledBy     []int
	KillKind     string
	KillDetail   string
	Equivalent   bool
	TCEChecked   bool
	DuplicateOf  string
	tceSum       [32]byte
	Duration     time.Duration
}

type BaselineFailure struct {
	Task  string `json:"task"`
	Index int    `json:"index"`
	SQL   string `json:"sql"`
	Err   string `json:"err"`
}

type Baseline struct {
	SQLiteVersion string
	SourceID      string
	Failures      []BaselineFailure
	SetupTime     time.Duration
}

func (c *Config) defaults() {
	if c.Workers <= 0 {
		c.Workers = max(1, min(4, runtime.NumCPU()/2))
	}
	if c.Jobs <= 0 {
		c.Jobs = max(1, runtime.NumCPU()/c.Workers)
	}
	if c.CaseTimeout <= 0 {
		c.CaseTimeout = 5 * time.Second
	}
	if c.Budget <= 0 {
		c.Budget = 30 * time.Minute
	}
	if c.Logf == nil {
		c.Logf = func(string, ...any) {}
	}
}

func Evaluate(ctx context.Context, cfg Config, tasks map[string]bench.Task, srcs map[string][]byte, ms []Mutant) ([]Result, Baseline, error) {
	cfg.defaults()
	var base Baseline
	env := validate.CheckEnv(ctx)
	if ok, why := env.CanRun(validate.StageBuild); !ok {
		return nil, base, errors.New(why)
	}
	src, err := filepath.Abs(cfg.Src)
	if err != nil {
		return nil, base, err
	}
	cfg.Src = src
	ctx, cancel := context.WithTimeout(ctx, cfg.Budget)
	defer cancel()

	start := time.Now()
	workers, err := newWorkers(ctx, cfg, &env, min(cfg.Workers, max(1, len(ms))), srcs)
	if err != nil {
		return nil, base, err
	}
	base.SetupTime = time.Since(start)
	cfg.Logf("setup: %d workers (make -j%d) in %s, sandbox %s", len(workers), cfg.Jobs, base.SetupTime.Round(time.Millisecond), workers[0].runner.SandboxName())

	q := workers[0].querier()
	base.SQLiteVersion, base.SourceID, err = bench.EngineInfo(ctx, q)
	if err != nil {
		return nil, base, fmt.Errorf("baseline: %w", err)
	}
	ignore := map[string]map[int]bool{}
	for _, id := range slices.Sorted(maps.Keys(tasks)) {
		t := tasks[id]
		for i, tc := range t.Tests {
			if r := bench.CheckCaseOn(ctx, q, tc); !r.Pass {
				base.Failures = append(base.Failures, BaselineFailure{Task: id, Index: i, SQL: tc.SQL, Err: r.Err})
				if ignore[id] == nil {
					ignore[id] = map[int]bool{}
				}
				ignore[id][i] = true
			}
		}
	}
	cfg.Logf("baseline: %s, %d failing bench cases", base.SQLiteVersion, len(base.Failures))

	results := make([]Result, len(ms))
	jobs := make(chan int)
	var done, killed, compiling int
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, w := range workers {
		wg.Go(func() {
			for i := range jobs {
				r := w.eval(ctx, ms[i], tasks[ms[i].Task], ignore[ms[i].Task])
				results[i] = r
				mu.Lock()
				done++
				if r.Compiles {
					compiling++
				}
				if r.Bench == Killed {
					killed++
				}
				if done%25 == 0 || done == len(ms) {
					cfg.Logf("%d/%d mutants (%d compile, %d killed) after %s", done, len(ms), compiling, killed, time.Since(start).Round(time.Second))
				}
				mu.Unlock()
			}
		})
	}
	for i := range ms {
		select {
		case jobs <- i:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, base, fmt.Errorf("mutation run exceeded its budget of %s (%d/%d done): %w", cfg.Budget, done, len(ms), err)
	}
	comparable := true
	for _, w := range workers[1:] {
		for f, b := range workers[0].tceBase {
			comparable = comparable && bytes.Equal(b, w.tceBase[f])
		}
	}
	if !comparable {
		cfg.Logf("TCE: original objects differ between workers; survivor duplicate detection disabled")
		return results, base, nil
	}
	first := map[[32]byte]string{}
	for i := range results {
		r := &results[i]
		if !r.TCEChecked || r.Equivalent {
			continue
		}
		if id, ok := first[r.tceSum]; ok {
			r.DuplicateOf = id
		} else {
			first[r.tceSum] = ms[i].ID
		}
	}
	return results, base, nil
}

type worker struct {
	cfg     Config
	env     *validate.EnvReport
	dir     string
	ov      *validate.Overlay
	build   string
	shell   string
	runner  *validate.Runner
	srcs    map[string][]byte
	tceBase map[string][]byte
	dirty   string
}

func newWorkers(ctx context.Context, cfg Config, env *validate.EnvReport, n int, srcs map[string][]byte) ([]*worker, error) {
	workers := make([]*worker, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() { workers[i], errs[i] = newWorker(ctx, cfg, env, i, srcs) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("worker %d: %w", i, err)
		}
	}
	return workers, nil
}

func newWorker(ctx context.Context, cfg Config, env *validate.EnvReport, id int, srcs map[string][]byte) (*worker, error) {
	dir, err := filepath.Abs(filepath.Join(cfg.WorkDir, "w"+strconv.Itoa(id)))
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	ov, err := validate.NewOverlay(cfg.Src, filepath.Join(dir, "tree"))
	if err != nil {
		return nil, err
	}
	w := &worker{cfg: cfg, env: env, dir: dir, ov: ov, build: filepath.Join(dir, "build"), srcs: srcs, tceBase: map[string][]byte{}}
	for f := range srcs {
		if err := ov.Materialize(f); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(w.build, 0o755); err != nil {
		return nil, err
	}
	w.runner = validate.NewRunner().Bind([]string{cfg.Src, ov.Dir}, []string{w.build, dir})
	w.runner.Warn = func(msg string) { cfg.Logf("sandbox: %s", msg) }
	for _, c := range (sqlite.Adapter{}).BuildSteps(engine.Workspace{Src: ov.Dir, Build: w.build}) {
		if c.Name == "make" {
			c = w.makeCmd()
		}
		if res := w.runner.Run(ctx, c); !res.OK() {
			return nil, fmt.Errorf("%s: %w", c.Name, runError(res, 15))
		}
	}
	w.shell = filepath.Join(dir, "sqlite3d.sh")
	script := fmt.Sprintf("#!/bin/sh\nulimit -v 4194304 2>/dev/null\nulimit -t %d 2>/dev/null\nexec %q \"$@\"\n",
		int(cfg.CaseTimeout.Seconds())+1, filepath.Join(w.build, "sqlite3d"))
	if err := os.WriteFile(w.shell, []byte(script), 0o755); err != nil {
		return nil, err
	}
	if !cfg.NoTCE {
		for f := range srcs {
			obj, err := w.tceCompile(ctx, f)
			if err != nil {
				return nil, fmt.Errorf("TCE baseline for %s: %w", f, err)
			}
			w.tceBase[f] = obj
		}
	}
	return w, nil
}

func (w *worker) makeCmd() engine.Command {
	return engine.Command{
		Name:    "make",
		Argv:    []string{"make", "-j" + strconv.Itoa(w.cfg.Jobs), "sqlite3d"},
		Dir:     w.build,
		Timeout: 10 * time.Minute,
	}
}

func (w *worker) querier() bench.Querier {
	return bench.CLI{Bin: w.shell, Timeout: w.cfg.CaseTimeout}
}

func (w *worker) restore() error {
	if w.dirty == "" {
		return nil
	}
	if err := w.ov.WriteFile(w.dirty, w.srcs[w.dirty]); err != nil {
		return err
	}
	w.dirty = ""
	return nil
}

func (w *worker) eval(ctx context.Context, m Mutant, t bench.Task, ignore map[int]bool) (r Result) {
	start := time.Now()
	defer func() { r.Duration = time.Since(start) }()
	fail := func(stage, msg string) Result {
		r.CompileStage, r.CompileError = stage, w.sanitize(msg)
		return r
	}
	if err := w.restore(); err != nil {
		return fail("infra", err.Error())
	}
	w.dirty = m.File
	if _, err := w.ov.ApplyPatch(ctx, w.runner, []byte(m.Diff(w.srcs[m.File]))); err != nil {
		return fail("patch", err.Error())
	}

	p := &validate.Pipeline{Engine: sqlite.Adapter{}, Runner: w.runner, Env: w.env, MaxLevel: validate.L1}
	rep := p.Run(ctx, validate.Input{WS: engine.Workspace{Src: w.ov.Dir, Build: w.build}, Base: w.cfg.Src, Changed: []string{m.File}})
	if st := rep.Stage(validate.StageSyntax); st.Status != validate.StatusPass {
		msg := st.Reason
		if len(st.Failures) > 0 {
			msg = st.Failures[0].String()
		}
		return fail("syntax", msg)
	}
	if res := w.runner.Run(ctx, w.makeCmd()); !res.OK() {
		return fail("build", firstError(res.Output()))
	}
	r.Compiles = true

	q := w.querier()
	r.Bench = Survived
	for i, tc := range t.Tests {
		if ignore[i] {
			continue
		}
		cr := bench.CheckCaseOn(ctx, q, tc)
		if cr.Pass {
			continue
		}
		if r.Bench == Survived {
			r.Bench = Killed
			r.KillKind = killKind(tc, cr.Err)
			r.KillDetail = w.sanitize(fmt.Sprintf("case %d %s: %s", i, tc.SQL, cr.Err))
		}
		r.KilledBy = append(r.KilledBy, i)
	}
	if r.Bench == Survived && !w.cfg.NoTCE {
		obj, err := w.tceCompile(ctx, m.File)
		if err == nil {
			r.TCEChecked = true
			r.Equivalent = bytes.Equal(obj, w.tceBase[m.File])
			r.tceSum = sha256.Sum256(append([]byte(m.File+"\x00"), obj...))
		} else {
			w.cfg.Logf("%s: TCE compile failed: %v", m.ID, err)
		}
	}
	return r
}

func (w *worker) tceCompile(ctx context.Context, file string) ([]byte, error) {
	c := (sqlite.Adapter{}).SyntaxCheck(engine.Workspace{Src: w.ov.Dir, Build: w.build}, file)
	out := filepath.Join(w.dir, "tce.o")
	var argv []string
	for _, a := range c.Argv {
		if a == "-fsyntax-only" {
			argv = append(argv, "-c", "-O2", "-g0", "-DNDEBUG", "-fno-ident", "-o", out)
			continue
		}
		argv = append(argv, a)
	}
	c.Argv, c.Name = argv, "tce"
	_ = os.Remove(out)
	if res := w.runner.Run(ctx, c); !res.OK() {
		return nil, runError(res, 5)
	}
	return os.ReadFile(out)
}

func (w *worker) sanitize(s string) string {
	s = strings.ReplaceAll(s, w.ov.Dir+"/", "")
	s = strings.ReplaceAll(s, w.build+"/", "")
	s = strings.ReplaceAll(s, w.dir+"/", "")
	s = strings.ReplaceAll(s, w.cfg.Src+"/", "")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

func runError(res validate.RunResult, lines int) error {
	out := tailLines(res.Output(), lines)
	if res.Err != nil {
		return fmt.Errorf("%w: %s", res.Err, out)
	}
	return fmt.Errorf("exit %d: %s", res.ExitCode, out)
}

func killKind(tc bench.TestCase, err string) string {
	switch {
	case strings.Contains(err, "deadline exceeded") || strings.Contains(err, "CPU time limit") || strings.Contains(err, "signal: killed"):
		return "timeout"
	case strings.Contains(err, "Assertion"):
		return "assert"
	case strings.Contains(err, "signal:") || strings.Contains(err, "core dumped") || strings.Contains(err, "exit status"):
		return "crash"
	case strings.HasPrefix(err, "got "):
		return "wrong_result"
	case tc.ExpectError != "":
		return "wrong_error"
	default:
		return "error"
	}
}

var reCompileErr = regexp.MustCompile(`(?m)^.*\berror\b.*$`)

func firstError(out string) string {
	if m := reCompileErr.FindString(out); m != "" {
		return m
	}
	return tailLines(out, 3)
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
