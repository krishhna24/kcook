package validate

import (
	"context"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
)

type fakeEngine struct{}

func (fakeEngine) Conventions() []engine.ComplianceRule                { return nil }
func (fakeEngine) SyntaxPrep(engine.Workspace) []engine.Command        { return nil }
func (fakeEngine) SyntaxCheck(engine.Workspace, string) engine.Command { return engine.Command{} }
func (fakeEngine) BuildSteps(ws engine.Workspace) []engine.Command {
	return []engine.Command{{Name: "make", Argv: []string{"true"}, Dir: ws.Build}}
}

func (fakeEngine) SQLCommand(ws engine.Workspace, dir, sql string) (engine.Command, bool) {
	return engine.Command{Name: "sql", Argv: []string{"sh", "-c", "cat >/dev/null; echo ok"}, Dir: dir, Stdin: sql}, true
}

type brokenSanitizer struct{ fakeEngine }

func (brokenSanitizer) SanitizerProbe(dir string) []engine.Command {
	return []engine.Command{{Name: "sanitizer-probe-cc", Argv: []string{"sh", "-c", "echo 'cannot find -lasan' >&2; exit 1"}, Dir: dir}}
}

func (brokenSanitizer) SanitizerSteps(engine.Workspace) ([]engine.Command, []string, string) {
	panic("must not build after a failed probe")
}

func (brokenSanitizer) ScriptCommand(engine.Workspace, string, string, bool) (engine.Command, bool) {
	return engine.Command{}, false
}

func (brokenSanitizer) SourceLocation(engine.Workspace, string, int) (string, int, bool) {
	return "", 0, false
}

func TestBoundaryStagesSkipWithReason(t *testing.T) {
	env := EnvReport{Tools: []Tool{{Name: "cc", Found: true}, {Name: "make", Found: true}}}
	runner := NewRunner()
	runner.Mode = SandboxNone
	in := Input{
		WS:        engine.Workspace{Src: t.TempDir(), Build: t.TempDir()},
		Cases:     []SQLCase{{Name: "c", SQL: "SELECT 1;", Want: "ok"}},
		Functions: []engine.FunctionShape{{SQLName: "f", NArg: 1, Deterministic: true}},
	}
	run := func(e engine.Validator, opt BoundaryOptions) Report {
		p := &Pipeline{Engine: e, Runner: runner, Env: &env, Testfixture: TestfixtureOptions{Disabled: true}, Boundary: opt}
		return p.Run(context.Background(), in)
	}
	base := run(fakeEngine{}, BoundaryOptions{})
	if s := base.Stage(StageSQL); s.Status != StatusPass {
		t.Fatalf("sql stage %s %v", s.Status, s.Failures)
	}
	tests := []struct {
		name     string
		e        engine.Validator
		opt      BoundaryOptions
		boundary string
		consist  string
	}{
		{"disabled", fakeEngine{}, BoundaryOptions{}, "disabled", "disabled"},
		{"no sanitizer", fakeEngine{}, BoundaryOptions{Enabled: true, Consistency: true}, "engine has no sanitizer build", "no engine.Sanitizer"},
		{"broken toolchain", brokenSanitizer{}, BoundaryOptions{Enabled: true}, "sanitizer toolchain unavailable (sanitizer-probe-cc failed: cannot find -lasan)", "disabled"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := run(tc.e, tc.opt)
			b, c := rep.Stage(StageBoundary), rep.Stage(StageConsistency)
			if b.Status != StatusSkip || !strings.Contains(b.Reason, tc.boundary) {
				t.Errorf("boundary %s %q, want skip containing %q", b.Status, b.Reason, tc.boundary)
			}
			if c.Status != StatusSkip || !strings.Contains(c.Reason, tc.consist) {
				t.Errorf("consistency %s %q, want skip containing %q", c.Status, c.Reason, tc.consist)
			}
			if rep.Verdict != base.Verdict {
				t.Errorf("verdict %s, want %s (skipped optional stages must not change it)", rep.Verdict, base.Verdict)
			}
		})
	}
	in.Functions = nil
	rep := run(fakeEngine{}, BoundaryOptions{Enabled: true, Consistency: true})
	if r := rep.Stage(StageBoundary).Reason; !strings.Contains(r, "Input.Functions is empty") {
		t.Errorf("no functions: %q", r)
	}
}
