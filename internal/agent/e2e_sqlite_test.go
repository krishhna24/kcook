package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/memory"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

const repoRoot = "../.."

func sqliteSrc(t *testing.T) string {
	t.Helper()
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout")
	}
	return src
}

func instrCode(t *testing.T, src string) (good, bad string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(src, "src", "func.c"))
	if err != nil {
		t.Fatal(err)
	}
	fd, err := bench.FindFunc(b, "instrFunc")
	if err != nil {
		t.Fatal(err)
	}
	good = string(b[fd.Def.Start:fd.Def.End])
	diff := mustRead(t, filepath.Join(repoRoot, "testdata", "mutate", "diffs", "instr.OBO.257.11.p.diff"))
	var from, to string
	for l := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++"):
		case strings.HasPrefix(l, "-"):
			from = l[1:]
		case strings.HasPrefix(l, "+"):
			to = l[1:]
		}
	}
	if from == "" || !strings.Contains(good, from) {
		t.Fatalf("mutant line %q not in instrFunc", from)
	}
	return good, strings.Replace(good, from, to, 1)
}

func instrReply(code string) llm.FakeStep {
	return llm.Reply("```c callback\n"+code+"\n```\n```c registration\nFUNCTION(instr, 2, 0, 0, instrFunc ),\n```\n",
		llm.Usage{InputTokens: 3000, OutputTokens: 700})
}

type sqliteRun struct {
	res   *Result
	store *store.Store
	fake  *llm.Fake
	log   string
}

func runInstr(t *testing.T, level validate.Level, replies ...llm.FakeStep) sqliteRun {
	t.Helper()
	src := sqliteSrc(t)
	ctx := context.Background()
	env := validate.CheckEnv(ctx)
	if ok, why := env.CanRun(validate.StageBuild); !ok {
		t.Skip(why)
	}
	suite, err := bench.LoadSuite(filepath.Join(repoRoot, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mask *bench.MaskSpec
	for _, tk := range suite.Tasks {
		if tk.ID == "masked-instr" {
			mask = tk.Mask
		}
	}
	work := t.TempDir()
	t0 := time.Now()
	r, mres, err := PrepareTree(ctx, src, filepath.Join(work, "tree"), mask)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("prepared masked tree in %s (%d removals)", time.Since(t0).Round(time.Millisecond), len(mres.Removals))
	masked := mustRead(t, filepath.Join(r.Root, "src", "func.c"))
	if strings.Contains(masked, "instrFunc") {
		t.Fatal("mask left instrFunc in the tree")
	}

	task, err := characterize.LoadTask(filepath.Join(repoRoot, "testdata", "tasks", "instr.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	spec := SpecFromTask(task)
	brief := &synth.Brief{
		Siblings: []synth.Sibling{
			{
				SQLName: "hex", Callback: "hexFunc", File: "src/func.c", Macro: "FUNCTION", Table: "aBuiltinFunc",
				Registration: "FUNCTION(hex,                1, 0, 0, hexFunc          ),", Score: 5,
			},
			{
				SQLName: "unicode", Callback: "unicodeFunc", File: "src/func.c", Macro: "FUNCTION", Table: "aBuiltinFunc",
				Registration: "FUNCTION(unicode,            1, 0, 0, unicodeFunc      ),", Score: 5,
			},
		},
		TargetFile: "src/func.c",
	}
	st := openStore(t, work)
	fake := llm.NewFake(replies...)
	budget, err := llm.NewBudget(fake, llm.BudgetOptions{CapUSD: 5, Prices: llm.PlaceholderPrices()})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.NewManager(filepath.Join(work, "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	var logb strings.Builder
	cfg := Config{
		Store: st, LLM: budget, Budget: budget, Prices: llm.PlaceholderPrices(), Model: llm.PlaceholderModel,
		Temperature: new(0.0), Characterizer: StaticCharacterizer{Brief: brief}, Planner: SingleUnitPlanner{},
		Validator: PipelineValidator{Pipeline: &validate.Pipeline{
			Engine: sqliteAdapter, Env: &env, MaxLevel: level,
			Testfixture: validate.TestfixtureOptions{Disabled: true},
		}},
		Memory: memory.New(st, memory.DefaultGate), Shape: SQLiteShape, ExcludeSelfFromMemory: true,
		Repo: r, Worktrees: wt, BuildRoot: filepath.Join(work, "build"), ReportDir: filepath.Join(work, "reports"),
		MaxLevel: level, Log: &logb,
	}
	t0 = time.Now()
	res, err := Run(ctx, cfg, Job{Spec: spec, Cases: CasesFromSpec(spec)})
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, logb.String())
	}
	t.Logf("run took %s: stop=%s attempts=%d repairs=%d tools=%d memory=%q", time.Since(t0).Round(time.Millisecond),
		res.Stop, res.Attempts, res.Repairs, res.ToolCalls, res.Memory)
	t.Logf("log:\n%s", logb.String())
	if strings.Contains(mustRead(t, filepath.Join(src, "src", "func.c")), "KCOOK") {
		t.Fatal("the source checkout was modified")
	}
	return sqliteRun{res: res, store: st, fake: fake, log: logb.String()}
}

func checkReport(t *testing.T, res *Result) {
	t.Helper()
	md := mustRead(t, filepath.Join(res.ReportDir, "report.md"))
	if !strings.Contains(md, res.SessionID) || !strings.Contains(md, "instrFunc") {
		t.Errorf("report.md incomplete:\n%s", md)
	}
}

func TestSQLiteMaskedInstrL1(t *testing.T) {
	good, _ := instrCode(t, sqliteSrc(t))
	run := runInstr(t, validate.L1, instrReply(good))
	if !run.res.Passed {
		t.Fatalf("stop %s", run.res.Stop)
	}
	if !strings.Contains(run.res.Memory, "not stored: quality gate") {
		t.Errorf("an L1 pass must not reach memory: %q", run.res.Memory)
	}
	checkReport(t, run.res)
}

func TestSQLiteMaskedInstrL3(t *testing.T) {
	if testing.Short() {
		t.Skip("builds SQLite")
	}
	good, _ := instrCode(t, sqliteSrc(t))
	run := runInstr(t, validate.L3, instrReply(good))
	if !run.res.Passed || run.res.Repairs != 0 {
		t.Fatalf("stop %s repairs %d", run.res.Stop, run.res.Repairs)
	}
	sols, err := run.store.AllSolutions(context.Background())
	if err != nil || len(sols) != 1 || sols[0].SQLName != "instr" || sols[0].Gate != memory.DefaultGate.String() {
		t.Fatalf("memory: %+v %v", sols, err)
	}
	if !strings.Contains(run.res.Diff, "+static void instrFunc(") || !strings.Contains(run.res.Diff, "+    FUNCTION(instr, 2, 0, 0, instrFunc ),") {
		t.Errorf("diff:\n%s", run.res.Diff)
	}
	checkReport(t, run.res)
}

func TestSQLiteMaskedInstrRepairsOffByOne(t *testing.T) {
	if testing.Short() {
		t.Skip("builds SQLite twice")
	}
	good, bad := instrCode(t, sqliteSrc(t))
	run := runInstr(t, validate.L3, instrReply(bad), instrReply(good))
	if !run.res.Passed || run.res.Repairs != 1 {
		t.Fatalf("stop %s repairs %d", run.res.Stop, run.res.Repairs)
	}
	reqs := run.fake.Requests()
	repair := reqs[1].Messages[0].Content
	for _, want := range []string{"wrong_result", "| `SELECT instr('hello', 'l');` | 3 | 4 |", "int N = 2;"} {
		if !strings.Contains(repair, want) {
			t.Errorf("repair prompt lacks %q:\n%s", want, repair)
		}
	}
	fixes, _ := run.store.FixesByKind(context.Background(), string(validate.KindWrongResult), 0)
	if len(fixes) != 1 || !strings.Contains(fixes[0].Fix, "+  int N = 1;") {
		t.Errorf("fix memory %+v", fixes)
	}
	checkReport(t, run.res)
}

func TestSQLiteBenchAgentMaskedInstr(t *testing.T) {
	src := sqliteSrc(t)
	good, _ := instrCode(t, src)
	ctx := context.Background()
	env := validate.CheckEnv(ctx)
	if ok, why := env.CanRun(validate.StageSyntax); !ok {
		t.Skip(why)
	}
	suite, err := bench.LoadSuite(filepath.Join(repoRoot, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	var task bench.Task
	for _, tk := range suite.Tasks {
		if tk.ID == "masked-instr" {
			task = tk
		}
	}
	work := t.TempDir()
	st := openStore(t, work)
	fake := llm.NewFake(instrReply(good))
	ba := &Bench{Source: src, WorkDir: work, Configure: func(_ context.Context, bt bench.Task, tree string) (Config, error) {
		if _, err := os.Stat(filepath.Join(tree, "src", "func.c")); err != nil {
			return Config{}, err
		}
		budget, err := llm.NewBudget(fake, llm.BudgetOptions{CapUSD: 1, Prices: llm.PlaceholderPrices()})
		if err != nil {
			return Config{}, err
		}
		brief := &synth.Brief{TargetFile: "src/func.c", Siblings: []synth.Sibling{{
			SQLName: "hex", Callback: "hexFunc",
			File: "src/func.c", Macro: "FUNCTION", Table: "aBuiltinFunc", Registration: "FUNCTION(hex, 1, 0, 0, hexFunc ),",
		}}}
		return Config{
			Store: st, LLM: budget, Budget: budget, Prices: llm.PlaceholderPrices(), Model: llm.PlaceholderModel,
			Characterizer: StaticCharacterizer{Brief: brief}, Planner: SingleUnitPlanner{},
			Validator: PipelineValidator{Pipeline: &validate.Pipeline{Engine: sqliteAdapter, Env: &env, MaxLevel: validate.L1}},
			Memory:    memory.New(st, memory.DefaultGate), Shape: SQLiteShape, MaxLevel: validate.L1,
			ReportDir: filepath.Join(work, "reports"),
		}, nil
	}}
	t0 := time.Now()
	a, err := ba.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("bench attempt in %s: tools=%d repairs=%d cost=$%.4f err=%q", time.Since(t0).Round(time.Millisecond), a.ToolCalls, a.RepairIterations, a.CostUSD, a.Err)
	if a.Err != "" || !strings.Contains(a.Patch, "+static void instrFunc(") || a.CostUSD <= 0 || a.Tokens.Input == 0 {
		t.Fatalf("attempt %+v", a)
	}
	ents, _ := os.ReadDir(work)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "kcook-bench-") {
			t.Errorf("per-task dir %s not removed", e.Name())
		}
	}
}

func TestSQLiteRealCharacterizationNoFallback(t *testing.T) {
	src := sqliteSrc(t)
	ctx := context.Background()
	suite, err := bench.LoadSuite(filepath.Join(repoRoot, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mask *bench.MaskSpec
	for _, tk := range suite.Tasks {
		if tk.ID == "masked-instr" {
			mask = tk.Mask
		}
	}
	r, _, err := PrepareTree(ctx, src, filepath.Join(t.TempDir(), "tree"), mask)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Build(ctx, r.Root, index.Options{})
	if err != nil {
		t.Fatal(err)
	}
	regs, err := sqliteAdapter.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	task, err := characterize.LoadTask(filepath.Join(repoRoot, "testdata", "tasks", "instr.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	source := characterize.NewDirSource(r.Root)
	var notes []string
	char := &AutoCharacterizer{
		Primary: &CharacterizeAdapter{
			Index: ix, Registrations: regs, Source: source, Request: task.Request(),
			Options: characterize.Options{Context: characterize.ContextOptions{
				Predict: true, Ranker: characterize.ViewRanker{CostAware: true},
				MaxFanIn: 50, Budget: characterize.Budget{MaxTokens: 8000},
			}},
		},
		Fallback: &FallbackCharacterizer{Index: ix, Registrations: regs, Source: source, Exclude: task.Mask},
		Note:     func(s string) { notes = append(notes, s) },
	}
	b, err := char.Characterize(ctx, SpecFromTask(task))
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Fatalf("the fallback was used on the real tree: %q", notes)
	}
	if b.TargetFile != "src/func.c" || len(b.Siblings) == 0 || len(b.Templates) == 0 || len(b.Decls) == 0 {
		t.Fatalf("brief: target %q, %d siblings, %d templates, %d decls", b.TargetFile, len(b.Siblings), len(b.Templates), len(b.Decls))
	}
	for _, s := range b.Siblings {
		if s.Callback == "instrFunc" || strings.Contains(s.Source, "instrFunc") {
			t.Fatalf("masked callback leaked into the brief via %s", s.SQLName)
		}
	}
	t.Logf("M2 brief: %d siblings (first %s), %d templates, %d decls", len(b.Siblings), b.Siblings[0].Callback, len(b.Templates), len(b.Decls))
}
