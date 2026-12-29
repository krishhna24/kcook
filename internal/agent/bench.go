package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/repo"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

const DefaultBenchExamples = 2

type Bench struct {
	Label     string
	Source    string
	History   string
	WorkDir   string
	Seal      bool
	Examples  int
	Keep      bool
	Configure func(ctx context.Context, t bench.Task, tree string) (Config, error)
}

var _ bench.Agent = (*Bench)(nil)

func (b *Bench) Name() string {
	if b.Label == "" {
		return "kcook"
	}
	return b.Label
}

func (b *Bench) Run(ctx context.Context, t bench.Task) (bench.Attempt, error) {
	dir, err := os.MkdirTemp(b.WorkDir, "kcook-bench-"+safeID(t.ID)+"-")
	if err != nil {
		return bench.Attempt{}, err
	}
	if !b.Keep {
		defer func() { _ = os.RemoveAll(dir) }()
	}
	tree := filepath.Join(dir, "tree")
	var r repo.Repo
	if b.Seal {
		sw, err := bench.Seal(ctx, t, bench.SealSource{Tree: b.Source, History: b.History, Dest: tree})
		if err != nil {
			return bench.Attempt{}, fmt.Errorf("agent: seal %s: %w", t.ID, err)
		}
		if err := InitSnapshotRepo(ctx, sw.Dir); err != nil {
			return bench.Attempt{}, err
		}
		if r, err = repo.Register(ctx, sw.Dir, "sqlite", "HEAD"); err != nil {
			return bench.Attempt{}, err
		}
	} else {
		mask := t.Mask
		if t.Kind == bench.KindMissing {
			mask = nil
		}
		if r, _, err = PrepareTree(ctx, b.Source, tree, mask); err != nil {
			return bench.Attempt{}, err
		}
	}
	cfg, err := b.Configure(ctx, t, r.Root)
	if err != nil {
		return bench.Attempt{}, err
	}
	cfg.Repo = r
	if cfg.Worktrees, err = repo.NewManager(filepath.Join(dir, "worktrees")); err != nil {
		return bench.Attempt{}, err
	}
	cfg.BuildRoot = filepath.Join(dir, "build")
	cfg.SessionID = "bench-" + safeID(t.ID) + "-" + strings.TrimPrefix(NewSessionID(time.Now()), "run-")
	cfg.ExcludeSelfFromMemory = true

	n := b.Examples
	if n == 0 {
		n = DefaultBenchExamples
	}
	spec, cases := specFromBench(t, n)
	var spentBefore float64
	if cfg.Budget != nil {
		spentBefore = cfg.Budget.Spent()
	}
	res, err := Run(ctx, cfg, Job{Spec: spec, Cases: cases})
	if err != nil {
		return bench.Attempt{}, err
	}
	a := bench.Attempt{
		Patch:            res.Diff,
		Tokens:           bench.Tokens{Input: int64(res.Usage.InputTokens), Output: int64(res.Usage.OutputTokens), CacheRead: int64(res.Usage.CacheReadTokens), CacheWrite: int64(res.Usage.CacheWriteTokens)},
		CostUSD:          res.USD,
		ToolCalls:        res.ToolCalls,
		RepairIterations: res.Repairs,
		WallTime:         res.Duration,
	}
	if cfg.Budget != nil {
		a.CostUSD = cfg.Budget.Spent() - spentBefore
	}
	if !res.Passed {
		a.Err = res.Stop
	}
	return a, nil
}

func safeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func specFromBench(t bench.Task, n int) (synth.Spec, []validate.SQLCase) {
	sp := synth.Spec{Name: t.SQLName, Category: "scalar", Returns: "any"}
	for _, row := range t.Registration {
		macro, args, ok := synth.ParseRow(row)
		if !ok || len(args) < 2 {
			continue
		}
		if sp.Macro == "" {
			sp.Macro = macro
		}
		switch {
		case macro == "WAGGREGATE" || macro == "AGGREGATE":
			sp.Category = "aggregate"
		case strings.HasPrefix(macro, "WINDOWFUNC"):
			sp.Category = "window"
		}
		var na int
		if _, err := fmt.Sscan(args[1], &na); err == nil {
			sp.NArgs = append(sp.NArgs, na)
		}
	}
	argc := 0
	if len(sp.NArgs) > 0 {
		argc = max(sp.NArgs[0], 0)
	}
	var params []string
	for i := range argc {
		params = append(params, fmt.Sprintf("arg%d any", i+1))
		sp.ArgTypes = append(sp.ArgTypes, "any")
	}
	if len(sp.NArgs) > 0 && sp.NArgs[0] < 0 {
		params = append(params, "...")
	}
	sp.Signature = fmt.Sprintf("%s(%s) -> any", t.SQLName, strings.Join(params, ", "))
	sp.Description = strings.TrimSpace(bench.Spec(t)) + " Expected values are shown as quote() of the result."
	var cases []validate.SQLCase
	for i, tc := range t.Tests {
		if i == n {
			break
		}
		sp.Examples = append(sp.Examples, synth.Example{SQL: tc.SQL, Expected: strings.Join(tc.Expect, "\n")})
		c := validate.SQLCase{
			Name: fmt.Sprintf("example %d", i+1), SQL: bench.CanonicalSQL(tc.SQL) + ";",
			Want: strings.Join(tc.Expect, "\n"), WantError: tc.ExpectError,
		}
		cases = append(cases, c)
	}
	return sp, cases
}
