package mutate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/reforacle"
	"github.com/krishhna24/kcook/internal/validate"
)

const (
	OBench       = "bench"
	ORefBench    = "ref-bench"
	ORefBoundary = "ref-boundary"
	OBoundary    = "boundary"
	OConsistency = "consistency"
)

var PowerOracles = []string{OBench, ORefBench, ORefBoundary, OBoundary, OConsistency}

type PowerConfig struct {
	Src       string
	WorkDir   string
	CorpusDir string
	Suite     string
	DuckDB    string
	Mapping   string
	Workers   int
	Jobs      int
	Seed      uint64
	Sample    int
	IDs       []string
	Budget    time.Duration
	Logf      func(string, ...any)
}

type OracleOutcome struct {
	Killed     bool    `json:"killed"`
	Kind       string  `json:"kind,omitempty"`
	Detail     string  `json:"detail,omitempty"`
	Inputs     int     `json:"inputs,omitempty"`
	Seconds    float64 `json:"seconds"`
	Note       string  `json:"note,omitempty"`
	Discounted bool    `json:"discounted,omitempty"`
}

type PowerMutant struct {
	ID            string                   `json:"id"`
	Task          string                   `json:"task"`
	Function      string                   `json:"function"`
	Operator      string                   `json:"operator"`
	Original      string                   `json:"original,omitempty"`
	Mutated       string                   `json:"mutated,omitempty"`
	Group         string                   `json:"group"`
	Equivalent    bool                     `json:"equivalent,omitempty"`
	DuplicateOf   string                   `json:"duplicate_of,omitempty"`
	BuildSeconds  float64                  `json:"build_seconds"`
	BuildError    string                   `json:"build_error,omitempty"`
	CorpusBench   bool                     `json:"corpus_bench_killed"`
	Oracles       map[string]OracleOutcome `json:"oracles"`
	KilledBy      []string                 `json:"killed_by"`
	TotalSeconds  float64                  `json:"total_seconds"`
	benchMismatch bool
}

type InputSet struct {
	Task               string `json:"task"`
	BenchCandidates    int    `json:"bench_candidates"`
	BenchSkipped       int    `json:"bench_skipped_setup_or_limits"`
	BenchKept          int    `json:"bench_kept"`
	BoundaryCandidates int    `json:"boundary_candidates"`
	BoundaryKept       int    `json:"boundary_kept"`
	NotComparable      int    `json:"dropped_not_comparable"`
	BaselineDisagree   int    `json:"dropped_baseline_unexplained_disagreement"`
	BaselineError      int    `json:"dropped_baseline_error"`
	bench, boundary    []refInput
}

type refInput struct {
	Fn, SQL string
}

type PowerReport struct {
	SourceID      string        `json:"source_id"`
	DuckDB        string        `json:"duckdb_version"`
	Seed          uint64        `json:"seed"`
	SampleSize    int           `json:"killed_sample_size"`
	Workers       int           `json:"workers"`
	WallSeconds   float64       `json:"wall_seconds"`
	SetupSeconds  float64       `json:"setup_seconds"`
	Oracles       []string      `json:"oracles"`
	Inputs        []InputSet    `json:"reforacle_inputs"`
	Unmutated     []PowerMutant `json:"unmutated"`
	Mutants       []PowerMutant `json:"mutants"`
	BenchMismatch []string      `json:"bench_mismatches"`
}

type powerEngine struct {
	sqlite.Adapter
	jobs int
}

func (e powerEngine) BuildSteps(ws engine.Workspace) []engine.Command {
	return []engine.Command{
		{Name: "make", Argv: []string{"make", "-j" + strconv.Itoa(e.jobs), "sqlite3d", "sqlite3.c", "shell.c"}, Dir: ws.Build, Timeout: 10 * time.Minute},
		{Name: "link-shell", Argv: []string{"ln", "-sf", "sqlite3d", "sqlite3"}, Dir: ws.Build, Timeout: time.Minute},
	}
}

type cachedRef struct {
	reforacle.Engine
	mu sync.Mutex
	m  map[string]refAnswer
}

type refAnswer struct {
	rows []reforacle.Value
	err  error
}

func (c *cachedRef) Query(ctx context.Context, sql string) ([]reforacle.Value, error) {
	c.mu.Lock()
	a, ok := c.m[sql]
	c.mu.Unlock()
	if ok {
		return a.rows, a.err
	}
	rows, err := c.Engine.Query(ctx, sql)
	if _, ok := errors.AsType[*reforacle.SQLError](err); err == nil || ok {
		c.mu.Lock()
		c.m[sql] = refAnswer{rows, err}
		c.mu.Unlock()
	}
	return rows, err
}

func TaskShapes(t bench.Task) []engine.FunctionShape {
	var out []engine.FunctionShape
	for _, r := range bench.AllRegistrations([]byte(strings.Join(t.Registration, "\n"))) {
		reg := engine.Registration{SQLName: r.SQLName, Macro: r.Macro, Callbacks: map[string]string{}}
		if len(r.Args) > 1 {
			if n, err := strconv.Atoi(strings.TrimSpace(r.Args[1])); err == nil {
				reg.NArg, reg.NArgOK = n, true
			}
		}
		switch r.Macro {
		case "WAGGREGATE":
			if len(r.Args) > 7 {
				reg.Callbacks["xStep"] = strings.TrimSpace(r.Args[4])
				reg.Callbacks["xInverse"] = strings.TrimSpace(r.Args[7])
			}
		case "AGGREGATE", "AGGREGATE2":
			reg.Callbacks["xStep"] = "step"
		}
		out = append(out, sqlite.Shape(reg))
	}
	return out
}

func BoundaryRefInputs(fs engine.FunctionShape) []refInput {
	var bad []string
	var vals []validate.BoundaryValue
	for _, v := range validate.BoundaryValues {
		if v.Class == "error" || v.Long {
			bad = append(bad, v.SQL)
			continue
		}
		vals = append(vals, v)
	}
	var out []refInput
	if !fs.Aggregate && !fs.WindowOnly {
	calls:
		for _, c := range validate.BoundaryCalls(fs, 3) {
			if len(c.Setup) > 0 || strings.HasPrefix(c.SQL, "WITH c(r) AS MATERIALIZED") {
				continue
			}
			for _, b := range bad {
				if strings.Contains(c.SQL, b) {
					continue calls
				}
			}
			out = append(out, refInput{Fn: fs.SQLName, SQL: strings.TrimSuffix(c.SQL, ";")})
		}
		return out
	}
	n := max(fs.NArg, 1)
	anchors := []string{"NULL", "1", "'abc'"}
	seen := map[string]bool{}
	anchor := slices.Repeat([]string{"1"}, n)
	args := make([]string, n)
	for i := range args {
		args[i] = fmt.Sprintf("column%d", i+2)
	}
	a := strings.Join(args, ", ")
	row := func(seq int, t []string) string {
		return fmt.Sprintf("(%d, %s)", seq, strings.Join(t, ", "))
	}
	add := func(tuple []string) {
		rows := strings.Join([]string{row(1, tuple), row(2, anchor), row(3, tuple)}, ",")
		for _, sql := range []string{
			fmt.Sprintf("SELECT %s(%s) FROM (VALUES %s)", fs.SQLName, a, rows),
			fmt.Sprintf("SELECT %s(%s) OVER (ORDER BY column1 ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) FROM (VALUES %s)", fs.SQLName, a, rows),
		} {
			if !seen[sql] {
				seen[sql] = true
				out = append(out, refInput{Fn: fs.SQLName, SQL: sql})
			}
		}
	}
	for pos := range n {
		for _, an := range anchors {
			for _, v := range vals {
				t := slices.Repeat([]string{an}, n)
				t[pos] = v.SQL
				add(t)
			}
			if n == 1 {
				break
			}
		}
	}
	empty := make([]string, n)
	for i := range empty {
		empty[i] = fmt.Sprintf("column%d", i+1)
	}
	out = append(out, refInput{Fn: fs.SQLName, SQL: fmt.Sprintf("SELECT %s(%s) FROM (VALUES (%s)) WHERE 0", fs.SQLName, strings.Join(empty, ", "), strings.Repeat("1, ", n-1)+"1")})
	return out
}

func SelectPowerMutants(c *Corpus, sample int, seed uint64) (survivors, killed []Entry) {
	var pool []Entry
	for _, e := range c.Mutants {
		if e.BenchKilled {
			pool = append(pool, e)
		} else {
			survivors = append(survivors, e)
		}
	}
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	pick := r.Perm(len(pool))
	pick = pick[:min(sample, len(pick))]
	slices.Sort(pick)
	for _, i := range pick {
		killed = append(killed, pool[i])
	}
	return survivors, killed
}

type powerRun struct {
	cfg    PowerConfig
	env    validate.EnvReport
	tasks  map[string]bench.Task
	shapes map[string][]engine.FunctionShape
	ref    *cachedRef
	mapp   *reforacle.Mapping
	inputs map[string]*InputSet
	cache  string
	keep   map[string]bool
	mu     sync.Mutex
}

func Power(ctx context.Context, cfg PowerConfig) (*PowerReport, error) {
	if cfg.Workers <= 0 {
		cfg.Workers = max(1, min(5, runtime.NumCPU()/2))
	}
	if cfg.Jobs <= 0 {
		cfg.Jobs = max(2, runtime.NumCPU()/cfg.Workers)
	}
	if cfg.Sample <= 0 {
		cfg.Sample = 60
	}
	if cfg.Budget <= 0 {
		cfg.Budget = 75 * time.Minute
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, cfg.Budget)
	defer cancel()

	c, err := Load(cfg.CorpusDir)
	if err != nil {
		return nil, err
	}
	surv, killed := SelectPowerMutants(c, cfg.Sample, cfg.Seed)
	sel := slices.Concat(surv, killed)
	group := map[string]string{}
	for _, e := range surv {
		group[e.ID] = "survivor"
	}
	for _, e := range killed {
		group[e.ID] = "killed-sample"
	}
	if len(cfg.IDs) > 0 {
		want := map[string]bool{}
		for _, id := range cfg.IDs {
			want[id] = true
		}
		var sub []Entry
		for _, e := range c.Mutants {
			if want[e.ID] {
				sub = append(sub, e)
				if group[e.ID] == "" {
					group[e.ID] = "extra"
				}
			}
		}
		sel = sub
	}
	taskIDs := map[string]bool{}
	for _, e := range sel {
		taskIDs[e.Task] = true
	}
	ids := slices.Sorted(maps.Keys(taskIDs))
	tl, err := LoadTasks(cfg.Suite, ids)
	if err != nil {
		return nil, err
	}
	mp, err := reforacle.LoadMapping(cfg.Mapping)
	if err != nil {
		return nil, err
	}
	pr := &powerRun{
		cfg: cfg, tasks: map[string]bench.Task{}, shapes: map[string][]engine.FunctionShape{},
		ref: &cachedRef{Engine: &reforacle.DuckDB{Bin: cfg.DuckDB}, m: map[string]refAnswer{}}, mapp: mp,
		inputs: map[string]*InputSet{}, cache: sqlite.SanitizeCacheDir(), keep: map[string]bool{},
	}
	for _, t := range tl {
		pr.tasks[t.ID] = t
		pr.shapes[t.ID] = TaskShapes(t)
	}
	srcs, err := readSources(cfg.Src, tl)
	if err != nil {
		return nil, err
	}
	pr.env = validate.CheckEnv(ctx)
	if ok, why := pr.env.CanRun(validate.StageBuild); !ok {
		return nil, errors.New(why)
	}
	rep := &PowerReport{
		Seed: cfg.Seed, SampleSize: len(killed), Workers: cfg.Workers, Oracles: PowerOracles,
		SourceID: c.SourceID, BenchMismatch: []string{},
	}
	if rep.DuckDB, err = pr.ref.Version(ctx); err != nil {
		return nil, err
	}

	mcfg := Config{Src: cfg.Src, WorkDir: cfg.WorkDir, Workers: cfg.Workers, Jobs: cfg.Jobs, NoTCE: true, Logf: cfg.Logf}
	mcfg.defaults()
	workers, err := newWorkers(ctx, mcfg, &pr.env, cfg.Workers, srcs)
	if err != nil {
		return nil, err
	}
	cfg.Logf("setup: %d workers in %s", len(workers), time.Since(start).Round(time.Second))

	if err := pr.selectInputs(ctx, workers[0], ids); err != nil {
		return nil, err
	}
	for _, id := range ids {
		rep.Inputs = append(rep.Inputs, *pr.inputs[id])
	}
	rep.SetupSeconds = time.Since(start).Seconds()
	cfg.Logf("reforacle inputs selected after %s (%d DuckDB answers cached)", time.Since(start).Round(time.Second), len(pr.ref.m))

	type job struct {
		e     Entry
		diff  []byte
		unmut bool
	}
	var jobs []job
	for _, id := range ids {
		t := pr.tasks[id]
		jobs = append(jobs, job{e: Entry{ID: "unmutated:" + id, Task: id, Function: t.SQLName, File: t.Mask.File}, unmut: true})
	}
	for _, e := range sel {
		d, err := os.ReadFile(filepath.Join(cfg.CorpusDir, filepath.FromSlash(e.Diff)))
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job{e: e, diff: d})
	}
	results := make([]PowerMutant, len(jobs))
	ch := make(chan int)
	done := 0
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Go(func() {
			for i := range ch {
				j := jobs[i]
				r := pr.eval(ctx, w, j.e, j.diff)
				if j.unmut {
					r.Group = "unmutated"
				} else {
					r.Group = group[j.e.ID]
				}
				results[i] = r
				pr.mu.Lock()
				done++
				cfg.Logf("[%d/%d %s] %s: killed by %v (%.0fs)", done, len(jobs), time.Since(start).Round(time.Second), r.ID, r.KilledBy, r.TotalSeconds)
				pr.mu.Unlock()
			}
		})
	}
	for i := range jobs {
		select {
		case ch <- i:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(ch)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("power run exceeded its budget of %s (%d/%d done): %w", cfg.Budget, done, len(jobs), err)
	}
	for i, j := range jobs {
		if j.unmut {
			rep.Unmutated = append(rep.Unmutated, results[i])
		} else {
			rep.Mutants = append(rep.Mutants, results[i])
			if results[i].benchMismatch {
				rep.BenchMismatch = append(rep.BenchMismatch, results[i].ID)
			}
		}
	}
	rep.WallSeconds = time.Since(start).Seconds()
	rep.DiscountFalsePositives()
	return rep, nil
}

var KnownFalsePositives = map[string]string{
	"masked-json_quote/" + OConsistency: "json('[]') as an argument carries the JSON subtype in the literal call but not after it is stored in a column, so json_quote() legitimately returns '[]' vs '\"[]\"'. Subtypes never survive storage; the consistency stage should not use subtype-carrying values across query paths.",
	"masked-unixepoch/" + OConsistency:  "unixepoch() with no argument is 'now', which is stable only within one statement; the query paths run as separate statements, so a second boundary between them gives different values (flaky). PURE_DATE marks the function deterministic, but the zero-argument form is not.",
}

func (r *PowerReport) DiscountFalsePositives() {
	fp := map[string]bool{}
	for _, m := range r.Unmutated {
		for o, oc := range m.Oracles {
			if oc.Killed {
				fp[m.Task+"/"+o] = true
			}
		}
	}
	hard := map[string]bool{"crash": true, "sanitizer": true, "timeout": true, "assert": true}
	for i := range r.Mutants {
		m := &r.Mutants[i]
		for o, oc := range m.Oracles {
			if oc.Killed && fp[m.Task+"/"+o] && !hard[oc.Kind] {
				oc.Killed, oc.Discounted = false, true
				m.Oracles[o] = oc
			}
		}
		m.KilledBy = []string{}
		for _, o := range PowerOracles {
			if m.Oracles[o].Killed {
				m.KilledBy = append(m.KilledBy, o)
			}
		}
	}
}

func (pr *powerRun) selectInputs(ctx context.Context, w *worker, ids []string) error {
	o := &reforacle.Oracle{SQLite: reforacle.SQLiteShell{Bin: w.shell, Timeout: 10 * time.Second}, Ref: pr.ref, Mapping: pr.mapp}
	type item struct {
		task  string
		in    refInput
		bench bool
	}
	var items []item
	for _, id := range ids {
		t := pr.tasks[id]
		is := &InputSet{Task: id}
		pr.inputs[id] = is
		for _, tc := range t.Tests {
			if len(tc.Setup) > 0 || len(tc.Limits) > 0 {
				is.BenchSkipped++
				continue
			}
			items = append(items, item{id, refInput{Fn: t.SQLName, SQL: tc.SQL}, true})
			is.BenchCandidates++
		}
		for _, fs := range pr.shapes[id] {
			for _, in := range BoundaryRefInputs(fs) {
				items = append(items, item{id, in, false})
				is.BoundaryCandidates++
			}
		}
	}
	verdicts := make([]reforacle.Verdict, len(items))
	ch := make(chan int)
	var wg sync.WaitGroup
	for range 2 * pr.cfg.Workers {
		wg.Go(func() {
			for i := range ch {
				verdicts[i] = o.Compare(ctx, items[i].in.Fn, items[i].in.SQL)
			}
		})
	}
	for i := range items {
		ch <- i
	}
	close(ch)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, it := range items {
		is, v := pr.inputs[it.task], verdicts[i]
		switch {
		case v.Kind == reforacle.NotComparable:
			is.NotComparable++
		case v.Kind == reforacle.Error:
			is.BaselineError++
		case v.Unexplained():
			is.BaselineDisagree++
		case it.bench:
			is.BenchKept++
			is.bench = append(is.bench, it.in)
		default:
			is.BoundaryKept++
			is.boundary = append(is.boundary, it.in)
		}
	}
	return nil
}

func (pr *powerRun) eval(ctx context.Context, w *worker, e Entry, diff []byte) (r PowerMutant) {
	start := time.Now()
	t := pr.tasks[e.Task]
	r = PowerMutant{
		ID: e.ID, Task: e.Task, Function: e.Function, Operator: string(e.Operator), Original: e.Original, Mutated: e.Mutated, Equivalent: e.Equivalent,
		DuplicateOf: e.DuplicateOf, CorpusBench: e.BenchKilled, Oracles: map[string]OracleOutcome{}, KilledBy: []string{},
	}
	defer func() {
		r.TotalSeconds = round3(time.Since(start).Seconds())
		for _, o := range PowerOracles {
			if r.Oracles[o].Killed {
				r.KilledBy = append(r.KilledBy, o)
			}
		}
		pr.pruneCache()
	}()
	if err := w.restore(); err != nil {
		r.BuildError = err.Error()
		return r
	}
	if diff != nil {
		w.dirty = e.File
		if _, err := w.ov.ApplyPatch(ctx, w.runner, diff); err != nil {
			r.BuildError = "patch: " + err.Error()
			return r
		}
	}

	runner := *w.runner
	runner.TempRoot = filepath.Join(w.dir, "tmp")
	if err := os.MkdirAll(runner.TempRoot, 0o755); err != nil {
		r.BuildError = err.Error()
		return r
	}
	p := &validate.Pipeline{
		Engine: powerEngine{jobs: pr.cfg.Jobs}, Runner: &runner, Env: &pr.env, MaxLevel: validate.L3, RunAllL3: true,
		Testfixture: validate.TestfixtureOptions{Disabled: true},
		Boundary: validate.BoundaryOptions{
			Enabled: true, Consistency: true, Timeout: 30 * time.Second,
			CallTimeout: 15 * time.Second, MaxFailures: 1,
		},
	}
	rep := p.Run(ctx, validate.Input{WS: engine.Workspace{Src: w.ov.Dir, Build: w.build}, Base: pr.cfg.Src, Functions: pr.shapes[e.Task]})
	b := rep.Stage(validate.StageBuild)
	r.BuildSeconds = round3(b.Duration.Seconds())
	if b.Status != validate.StatusPass {
		msg := b.Reason
		if len(b.Failures) > 0 {
			msg = b.Failures[0].String()
		}
		r.BuildError = w.sanitize(msg)
		return r
	}
	for o, st := range map[string]validate.Stage{OBoundary: validate.StageBoundary, OConsistency: validate.StageConsistency} {
		sr := rep.Stage(st)
		oc := stageOutcome(w, sr)
		if diff == nil {
			var ns []string
			for _, n := range sr.Notes {
				if strings.Contains(n, " calls in ") || strings.Contains(n, " query paths, ") {
					ns = append(ns, n)
				}
			}
			oc.Note = strings.TrimPrefix(strings.Join(append([]string{oc.Note}, ns...), "; "), "; ")
		}
		r.Oracles[o] = oc
	}

	bs := time.Now()
	var bo OracleOutcome
	for i, tc := range t.Tests {
		bo.Inputs++
		if cr := bench.CheckCaseOn(ctx, w.querier(), tc); !cr.Pass {
			bo.Killed, bo.Kind = true, killKind(tc, cr.Err)
			bo.Detail = w.sanitize(fmt.Sprintf("case %d %s: %s", i, tc.SQL, cr.Err))
			break
		}
	}
	bo.Seconds = round3(time.Since(bs).Seconds())
	r.Oracles[OBench] = bo
	r.benchMismatch = diff != nil && bo.Killed != e.BenchKilled

	is := pr.inputs[e.Task]
	o := &reforacle.Oracle{SQLite: reforacle.SQLiteShell{Bin: w.shell, Timeout: 5 * time.Second}, Ref: pr.ref, Mapping: pr.mapp}
	r.Oracles[ORefBench] = refOutcome(ctx, w, o, is.bench)
	r.Oracles[ORefBoundary] = refOutcome(ctx, w, o, is.boundary)
	return r
}

func refOutcome(ctx context.Context, w *worker, o *reforacle.Oracle, ins []refInput) OracleOutcome {
	start := time.Now()
	var out OracleOutcome
	for _, in := range ins {
		out.Inputs++
		v := o.Compare(ctx, in.Fn, in.SQL)
		switch {
		case v.Kind == reforacle.Error && strings.HasPrefix(v.Details, "sqlite:"):
			out.Killed, out.Kind = true, "crash"
			if strings.Contains(v.Details, "deadline exceeded") {
				out.Kind = "timeout"
			}
		case v.Kind == reforacle.Error:
			out.Note = "reference error: " + v.Details
			continue
		case v.Unexplained():
			out.Killed, out.Kind = true, "wrong_result"
			if strings.HasPrefix(v.SQLite, "error:") {
				out.Kind = "error"
			}
		default:
			continue
		}
		out.Detail = w.sanitize(fmt.Sprintf("%s: sqlite %s, reference %s (%s)", in.SQL, v.SQLite, v.Ref, v.Details))
		break
	}
	out.Seconds = round3(time.Since(start).Seconds())
	return out
}

func stageOutcome(w *worker, st validate.StageResult) OracleOutcome {
	out := OracleOutcome{Seconds: round3(st.Duration.Seconds())}
	switch st.Status {
	case validate.StatusSkip:
		out.Note = "skipped: " + st.Reason
		return out
	case validate.StatusPass:
		return out
	}
	var real []validate.Failure
	for _, f := range st.Failures {
		if f.Kind == validate.KindInfra {
			if out.Note == "" {
				out.Note = w.sanitize("infra: " + f.Message)
			}
			continue
		}
		real = append(real, f)
	}
	if len(real) == 0 {
		return out
	}
	out.Killed, out.Kind = true, string(real[0].Kind)
	out.Detail = w.sanitize(real[0].String())
	return out
}

func (pr *powerRun) pruneCache() {
	if pr.cache == "" {
		return
	}
	pr.mu.Lock()
	defer pr.mu.Unlock()
	files, _ := filepath.Glob(filepath.Join(pr.cache, "sqlite3-*.o"))
	for _, f := range files {
		if len(pr.keep) == 0 {
			pr.keep[f] = true
		}
		if !pr.keep[f] {
			_ = os.Remove(f)
		}
	}
}

func WritePower(dir string, rep *PowerReport) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "power.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "power.md"), []byte(rep.Markdown()), 0o644)
}

func (r *PowerReport) Problems() []string {
	var out []string
	for _, m := range r.Unmutated {
		if m.BuildError != "" {
			out = append(out, fmt.Sprintf("unmutated %s: build error %q", m.Task, m.BuildError))
		}
		for _, o := range m.KilledBy {
			if KnownFalsePositives[m.Task+"/"+o] == "" {
				out = append(out, fmt.Sprintf("unexplained false positive on the unmutated %s: %s: %s", m.Task, o, m.Oracles[o].Detail))
			}
		}
	}
	for _, m := range r.Mutants {
		if m.BuildError != "" {
			out = append(out, fmt.Sprintf("%s: %s", m.ID, m.BuildError))
		}
	}
	if len(r.BenchMismatch) > 0 {
		out = append(out, fmt.Sprintf("bench verdicts differ from corpus.json: %v", r.BenchMismatch))
	}
	return out
}
