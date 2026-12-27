package validate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

type Status string

const (
	StatusPass Status = "pass"
	StatusFail Status = "fail"
	StatusSkip Status = "skip"
)

type StageResult struct {
	Stage    Stage
	Level    Level
	Status   Status
	Reason   string
	Failures []Failure
	Runs     []RunResult
	Duration time.Duration
	Notes    []string
	Tests    []TestfixtureSummary
}

type Verdict string

const (
	VerdictPass       Verdict = "pass"
	VerdictFail       Verdict = "fail"
	VerdictIncomplete Verdict = "incomplete"
)

type Report struct {
	Verdict  Verdict
	Stages   []StageResult
	Sandbox  string
	Warnings []string
}

func (r Report) Failures() []Failure {
	var out []Failure
	for _, s := range r.Stages {
		out = append(out, s.Failures...)
	}
	return out
}

func (r Report) FirstFailure() (Failure, bool) {
	f := r.Failures()
	if len(f) == 0 {
		return Failure{}, false
	}
	return f[0], true
}

func (r Report) Stage(s Stage) StageResult {
	for _, st := range r.Stages {
		if st.Stage == s {
			return st
		}
	}
	return StageResult{Stage: s}
}

type Input struct {
	WS        engine.Workspace
	Base      string
	Changed   []string
	Cases     []SQLCase
	TclTests  []string
	Functions []engine.FunctionShape
}

func (in Input) readOnly() []string {
	ro := []string{in.WS.Src, in.WS.Build}
	if in.Base != "" {
		ro = append(ro, in.Base)
	}
	return ro
}

type Pipeline struct {
	Engine      engine.Validator
	Runner      *Runner
	SQLLimits   Limits
	MaxLevel    Level
	Env         *EnvReport
	Testfixture TestfixtureOptions
	RunAllL3    bool
	Boundary    BoundaryOptions
}

func (p *Pipeline) Run(ctx context.Context, in Input) Report {
	runner := p.Runner
	if runner == nil {
		runner = NewRunner()
	}
	env := p.Env
	if env == nil {
		e := CheckEnv(ctx)
		env = &e
	}
	maxLevel := p.MaxLevel
	if maxLevel == 0 {
		maxLevel = L3
	}
	ro := []string{in.WS.Src}
	if in.Base != "" {
		ro = append(ro, in.Base)
	}
	var rw []string
	if in.WS.Build != "" {
		rw = append(rw, in.WS.Build)
	}
	build := runner.Bind(ro, rw)

	rep := Report{Sandbox: build.SandboxName()}
	if ok, why := env.TestfixtureReady(); !ok {
		rep.Warnings = append(rep.Warnings, "SQLite testfixture unavailable, L3 uses the sqlite3 shell only: "+why)
	} else if p.Testfixture.Disabled {
		rep.Warnings = append(rep.Warnings, "SQLite testfixture disabled, L3 uses the sqlite3 shell only")
	}

	stages := []struct {
		stage Stage
		run   func() StageResult
	}{
		{StageSyntax, func() StageResult { return p.syntax(ctx, build, env, in) }},
		{StageCompliance, func() StageResult { return p.compliance(in) }},
		{StageBuild, func() StageResult { return p.build(ctx, build, env, in) }},
		{StageSQL, func() StageResult { return p.sql(ctx, runner, in) }},
		{StageBoundary, func() StageResult { return p.boundary(ctx, runner, build, in) }},
		{StageConsistency, func() StageResult { return p.consistency(ctx, runner, in) }},
		{StageTestfixture, func() StageResult { return p.testfixture(ctx, runner, build, env, in) }},
	}
	failed, failedBelowL3 := false, false
	for _, s := range stages {
		var r StageResult
		switch {
		case failed && (failedBelowL3 || !p.RunAllL3 || s.stage.Level() != L3):
			r = skip(s.stage, "an earlier stage failed")
		case s.stage.Level() > maxLevel:
			r = skip(s.stage, fmt.Sprintf("above MaxLevel %s", maxLevel))
		case s.stage.Level() == L3 && rep.Stage(StageBuild).Status != StatusPass:
			r = skip(s.stage, "needs a successful build")
		default:
			start := time.Now()
			r = s.run()
			r.Duration = time.Since(start)
		}
		r.Stage, r.Level = s.stage, s.stage.Level()
		for i := range r.Failures {
			r.Failures[i].Stage, r.Failures[i].Level = s.stage, s.stage.Level()
		}
		if r.Status == "" {
			r.Status = StatusPass
			if len(r.Failures) > 0 {
				r.Status = StatusFail
			}
		}
		failed = failed || r.Status == StatusFail
		failedBelowL3 = failedBelowL3 || r.Status == StatusFail && r.Level < L3
		rep.Stages = append(rep.Stages, r)
	}

	rep.Verdict = VerdictPass
	for _, s := range rep.Stages {
		switch {
		case s.Status == StatusFail:
			rep.Verdict = VerdictFail
		case s.Status == StatusSkip && rep.Verdict == VerdictPass && !OptionalStage(s.Stage):
			rep.Verdict = VerdictIncomplete
		}
	}
	return rep
}

func OptionalStage(s Stage) bool {
	return s == StageTestfixture || s == StageBoundary || s == StageConsistency
}

func skip(s Stage, why string) StageResult {
	return StageResult{Stage: s, Status: StatusSkip, Reason: why}
}

func runSteps(ctx context.Context, r *Runner, cmds []engine.Command, roots []string, fallback Kind, st *StageResult) bool {
	for _, c := range cmds {
		res := r.Run(ctx, c)
		st.Runs = append(st.Runs, res)
		if res.OK() {
			continue
		}
		st.Failures = append(st.Failures, failuresFromRun(res, roots, fallback)...)
		return false
	}
	return true
}

func failuresFromRun(res RunResult, roots []string, fallback Kind) []Failure {
	switch {
	case res.Err != nil:
		return []Failure{{Kind: KindInfra, Message: fmt.Sprintf("%s: %v", res.Name, res.Err)}}
	case res.TimedOut:
		return []Failure{{Kind: KindTimeout, Message: fmt.Sprintf("%s timed out after %s", res.Name, res.Duration.Round(time.Millisecond))}}
	case res.Signal != "":
		k := KindCrash
		if res.Signal == "CPU time limit exceeded" {
			k = KindTimeout
		}
		return []Failure{{Kind: k, Message: fmt.Sprintf("%s killed by signal: %s", res.Name, res.Signal), Raw: tail(res.Output(), 20)}}
	}
	out := res.Output()
	var fails []Failure
	for _, f := range ParseCompilerOutput(out, roots[0]) {
		for _, root := range roots[1:] {
			if filepath.IsAbs(f.File) {
				f.File = relTo(root, f.File)
			}
		}
		fails = append(fails, f)
	}
	if len(fails) == 0 {
		fails = []Failure{{Kind: fallback, Message: fmt.Sprintf("%s failed with exit status %d", res.Name, res.ExitCode), Raw: tail(out, 30)}}
	}
	return fails
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (p *Pipeline) syntax(ctx context.Context, r *Runner, env *EnvReport, in Input) StageResult {
	if ok, why := env.CanRun(StageSyntax); !ok {
		return skip(StageSyntax, why)
	}
	var files []string
	for _, f := range in.Changed {
		if strings.HasSuffix(f, ".c") {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return skip(StageSyntax, "no changed .c files")
	}
	var st StageResult
	roots := []string{in.WS.Src, in.WS.Build}
	if !runSteps(ctx, r, p.Engine.SyntaxPrep(in.WS), roots, KindBuildError, &st) {
		return st
	}
	for _, f := range files {
		runSteps(ctx, r, []engine.Command{p.Engine.SyntaxCheck(in.WS, f)}, roots, KindCompileError, &st)
	}
	return st
}

func (p *Pipeline) compliance(in Input) StageResult {
	rules := p.Engine.Conventions()
	var st StageResult
	for _, f := range in.Changed {
		if !strings.HasSuffix(f, ".c") && !strings.HasSuffix(f, ".h") {
			continue
		}
		after, err := os.ReadFile(filepath.Join(in.WS.Src, filepath.FromSlash(f)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, File: f, Message: err.Error()})
			continue
		}
		var before []byte
		if in.Base != "" {
			before, _ = os.ReadFile(filepath.Join(in.Base, filepath.FromSlash(f)))
		}
		for _, rule := range rules {
			old := map[string]int{}
			if before != nil {
				for _, v := range rule.Check(engine.SourceFile{Path: f, Src: before}) {
					old[violationKey(v)]++
				}
			}
			for _, v := range rule.Check(engine.SourceFile{Path: f, Src: after}) {
				if k := violationKey(v); old[k] > 0 {
					old[k]--
					continue
				}
				st.Failures = append(st.Failures, Failure{
					Kind: Kind(v.Kind), File: v.File, Line: v.Line, Symbol: v.Symbol,
					Message: v.Message, Raw: v.Rule,
				})
			}
		}
	}
	return st
}

func violationKey(v engine.Violation) string { return v.Rule + "\x00" + v.Symbol + "\x00" + v.Message }

func (p *Pipeline) build(ctx context.Context, r *Runner, env *EnvReport, in Input) StageResult {
	if ok, why := env.CanRun(StageBuild); !ok {
		return skip(StageBuild, why)
	}
	steps := p.Engine.BuildSteps(in.WS)
	if len(steps) == 0 {
		return skip(StageBuild, "workspace is not a buildable engine tree")
	}
	var st StageResult
	runSteps(ctx, r, steps, []string{in.WS.Src, in.WS.Build}, KindBuildError, &st)
	return st
}
