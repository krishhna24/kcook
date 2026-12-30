package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/validate"
)

func newValidator(o benchOptions, trees *treeSet) (bench.Validator, error) {
	switch o.Validate {
	case "dry":
		return dryValidator{trees: trees}, nil
	case "full":
		return newBuildValidator(o, trees)
	}
	return nil, fmt.Errorf("--validate %q: want full or dry", o.Validate)
}

type dryValidator struct{ trees *treeSet }

func (d dryValidator) Validate(ctx context.Context, t bench.Task, a bench.Attempt) (bench.Verdict, error) {
	if strings.TrimSpace(a.Patch) == "" {
		return bench.Verdict{FailureKind: "empty_patch", Detail: "no patch"}, nil
	}
	root, masked, err := d.trees.root(ctx, t)
	if err != nil {
		return bench.Verdict{}, err
	}
	if err := os.MkdirAll(d.trees.o.Work, 0o755); err != nil {
		return bench.Verdict{}, err
	}
	dir, err := os.MkdirTemp(d.trees.o.Work, "dry-")
	if err != nil {
		return bench.Verdict{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ov, err := validate.NewOverlay(root, filepath.Join(dir, "tree"))
	if err != nil {
		return bench.Verdict{}, err
	}
	if err := writeMasked(ov, t, masked); err != nil {
		return bench.Verdict{}, err
	}
	if _, err := ov.ApplyPatch(ctx, validate.NewRunner(), []byte(a.Patch)); err != nil {
		return bench.Verdict{FailureKind: "apply", Detail: err.Error()}, nil
	}
	return bench.Verdict{FailureKind: "dry_run", Detail: "patch applies; not built (--validate dry)"}, nil
}

func writeMasked(ov *validate.Overlay, t bench.Task, masked bool) error {
	if masked || t.Mask == nil {
		return nil
	}
	src, err := os.ReadFile(filepath.Join(ov.Base, filepath.FromSlash(t.Mask.File)))
	if err != nil {
		return err
	}
	res, err := bench.Mask(*t.Mask, src, bench.MaskRemove)
	if err != nil {
		return err
	}
	return ov.WriteFile(t.Mask.File, res.Masked)
}

type buildValidator struct {
	o      benchOptions
	trees  *treeSet
	bwrap  string
	mu     sync.Mutex
	builds map[string]*treeBuild
}

type treeBuild struct {
	root, dir, ovDir, build string
	runner                  *validate.Runner
	configured              bool
	touched                 []string
}

func newBuildValidator(o benchOptions, trees *treeSet) (*buildValidator, error) {
	env := validate.CheckEnv(context.Background())
	if ok, why := env.CanRun(validate.StageBuild); !ok {
		return nil, fmt.Errorf("--validate full needs a build toolchain: %s (use --validate dry to check wiring only)", why)
	}
	bw, _ := exec.LookPath("bwrap")
	return &buildValidator{o: o, trees: trees, bwrap: bw, builds: map[string]*treeBuild{}}, nil
}

func (v *buildValidator) Validate(ctx context.Context, t bench.Task, a bench.Attempt) (bench.Verdict, error) {
	if strings.TrimSpace(a.Patch) == "" {
		return bench.Verdict{FailureKind: "empty_patch", Detail: "no patch"}, nil
	}
	root, masked, err := v.trees.root(ctx, t)
	if err != nil {
		return bench.Verdict{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	tb, err := v.tree(root)
	if err != nil {
		return bench.Verdict{}, err
	}
	ov, err := tb.reset()
	if err != nil {
		return bench.Verdict{}, err
	}
	if err := writeMasked(ov, t, masked); err != nil {
		return bench.Verdict{}, err
	}
	if t.Mask != nil && !masked {
		tb.touched = append(tb.touched, t.Mask.File)
	}
	files, err := ov.ApplyPatch(ctx, tb.runner, []byte(a.Patch))
	tb.touched = append(tb.touched, files...)
	if err != nil {
		return bench.Verdict{FailureKind: "apply", Detail: err.Error()}, nil
	}
	ws := engine.Workspace{Src: ov.Dir, Build: tb.build}
	if !tb.configured {
		for _, c := range (sqlite.Adapter{}).BuildSteps(ws) {
			if c.Name == "make" {
				continue
			}
			if res := tb.runner.Run(ctx, c); !res.OK() {
				runErr := res.Err
				if runErr == nil {
					runErr = fmt.Errorf("exit %d", res.ExitCode)
				}
				return bench.Verdict{}, fmt.Errorf("%s: %w: %s", c.Name, runErr, tail(res.Output(), 10))
			}
		}
		tb.configured = true
	}
	jobs := v.o.Jobs
	if jobs <= 0 {
		jobs = runtime.NumCPU()
	}
	mk := engine.Command{Name: "make", Argv: []string{"make", "-j" + strconv.Itoa(jobs), "sqlite3d"}, Dir: tb.build, Timeout: 15 * time.Minute}
	if res := tb.runner.Run(ctx, mk); !res.OK() {
		return bench.Verdict{FailureKind: "compile", Detail: tail(res.Output(), 15)}, nil
	}
	q, err := v.querier(tb)
	if err != nil {
		return bench.Verdict{}, err
	}
	names := []string{t.SQLName}
	if t.Mask != nil {
		names = t.Mask.Registrations
	}
	var quoted []string
	for _, n := range names {
		quoted = append(quoted, "'"+strings.ReplaceAll(n, "'", "''")+"'")
	}
	got, err := q.QueryColumn(ctx, fmt.Sprintf("SELECT count(DISTINCT name) FROM pragma_function_list WHERE name IN (%s)", strings.Join(quoted, ",")))
	if err != nil {
		return bench.Verdict{FailureKind: "crash", Detail: "registration check: " + err.Error()}, nil
	}
	if len(got) != 1 || got[0] != strconv.Itoa(len(names)) {
		return bench.Verdict{FailureKind: "not_registered", Detail: fmt.Sprintf("registered count %v of %v", got, names)}, nil
	}
	vd := bench.Verdict{Compiled: true}
	pass := len(t.Tests) > 0
	for _, tc := range t.Tests {
		cr := bench.CheckCaseOn(ctx, q, tc)
		vd.Cases = append(vd.Cases, cr)
		if !cr.Pass && pass {
			pass = false
			vd.FailureKind, vd.Detail = caseFailureKind(tc, cr.Err), cr.SQL+": "+cr.Err
		}
	}
	if len(t.Tests) == 0 {
		vd.FailureKind, vd.Detail = "no_oracle", "task has no test cases"
	}
	vd.Passed = pass
	return vd, nil
}

func (v *buildValidator) tree(root string) (*treeBuild, error) {
	if tb, ok := v.builds[root]; ok {
		return tb, nil
	}
	dir, err := filepath.Abs(filepath.Join(v.o.Work, "build", strconv.Itoa(len(v.builds))))
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	tb := &treeBuild{root: root, dir: dir, ovDir: filepath.Join(dir, "tree"), build: filepath.Join(dir, "build")}
	if err := os.MkdirAll(tb.build, 0o755); err != nil {
		return nil, err
	}
	tb.runner = validate.NewRunner().Bind([]string{root}, []string{dir})
	v.builds[root] = tb
	return tb, nil
}

func (tb *treeBuild) reset() (*validate.Overlay, error) {
	if err := os.RemoveAll(tb.ovDir); err != nil {
		return nil, err
	}
	ov, err := validate.NewOverlay(tb.root, tb.ovDir)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, f := range tb.touched {
		if err := ov.Materialize(f); err != nil {
			return nil, err
		}
		p := filepath.Join(ov.Dir, filepath.FromSlash(f))
		if _, err := os.Stat(p); err == nil {
			if err := os.Chtimes(p, now, now); err != nil {
				return nil, err
			}
		}
	}
	tb.touched = nil
	return ov, nil
}

func (v *buildValidator) querier(tb *treeBuild) (bench.Querier, error) {
	shell := filepath.Join(tb.dir, "sqlite3d.sh")
	cpu := int(v.o.CaseTO.Seconds()) + 1
	exe := fmt.Sprintf("%q", filepath.Join(tb.build, "sqlite3d"))
	if v.bwrap != "" {
		iso := bench.Isolation{
			Tree: tb.build, TreeMount: "/build", TreeReadOnly: true, Bwrap: v.bwrap,
			Deny: []string{v.o.Src, v.o.History},
		}
		args, err := iso.BwrapArgs()
		if err != nil {
			return nil, err
		}
		for i := range args {
			args[i] = fmt.Sprintf("%q", args[i])
		}
		exe = strings.Join(args, " ") + " /build/sqlite3d"
	}
	script := fmt.Sprintf("#!/bin/sh\nulimit -v 4194304 2>/dev/null\nulimit -t %d 2>/dev/null\nexec %s \"$@\"\n", cpu, exe)
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		return nil, err
	}
	return bench.CLI{Bin: shell, Timeout: v.o.CaseTO}, nil
}

func caseFailureKind(tc bench.TestCase, err string) string {
	switch {
	case strings.Contains(err, "deadline exceeded") || strings.Contains(err, "signal: killed"):
		return "timeout"
	case strings.Contains(err, "Assertion"):
		return "assert"
	case strings.Contains(err, "signal:") || strings.Contains(err, "core dumped") || strings.Contains(err, "exit status"):
		return "crash"
	case strings.HasPrefix(err, "got "):
		return "wrong_result"
	case tc.ExpectError != "":
		return "wrong_error"
	}
	return "error"
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
