package validate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
)

const tfNoSuchFunction = `Copying output to file /tmp/x/p.txt
kcook_charat-1.0...
Error: no such function: kcook_charat
kcook_charat-1.1...
Error: no such function: kcook_charat
! kcook_charat-4.0 expected: [1 {wrong number of arguments to function kcook_charat()}]
! kcook_charat-4.0 got:      [1 {no such function: kcook_charat}]
SQLite 2026-12-07 14:18:39 c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985
3 errors out of 4 tests on host Linux 64-bit
!Failures on these tests: kcook_charat-1.0 kcook_charat-1.1 kcook_charat-4.0
All memory allocations freed - no leaks
Maximum memory usage: 96264 bytes
`

const tfPass = `Copying output to file /tmp/x/p.txt
SQLite 2026-12-07 14:18:39 c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985
0 errors out of 40 tests on host Linux 64-bit
All memory allocations freed - no leaks
`

func TestParseTestfixtureOutput(t *testing.T) {
	sum, fails := ParseTestfixtureOutput("kcook_charat.test", tfNoSuchFunction)
	if sum.Errors != 3 || sum.Tests != 4 || len(sum.Failed) != 3 {
		t.Errorf("summary = %+v", sum)
	}
	if len(fails) != 3 {
		t.Fatalf("got %d failures: %v", len(fails), fails)
	}
	for i, want := range []struct {
		kind   Kind
		symbol string
	}{
		{KindRegistrationMissing, "kcook_charat-1.0"},
		{KindRegistrationMissing, "kcook_charat-1.1"},
		{KindWrongResult, "kcook_charat-4.0"},
	} {
		if fails[i].Kind != want.kind || fails[i].Symbol != want.symbol || fails[i].File != "kcook_charat.test" {
			t.Errorf("failure %d = %+v, want %s [%s]", i, fails[i], want.kind, want.symbol)
		}
	}
	if !strings.Contains(fails[2].Message, "wrong number of arguments") {
		t.Errorf("wrong_result message lacks the expected value: %q", fails[2].Message)
	}

	sum, fails = ParseTestfixtureOutput("test/func3.test", tfPass)
	if sum.Errors != 0 || sum.Tests != 40 || len(fails) != 0 {
		t.Errorf("pass: summary %+v, failures %v", sum, fails)
	}

	_, fails = ParseTestfixtureOutput("x.test", "2 errors out of 9 tests on h\n")
	if len(fails) != 1 || fails[0].Kind != KindWrongResult {
		t.Errorf("bare summary: %v", fails)
	}
	_, fails = ParseTestfixtureOutput("x.test", "1 errors out of 9 tests on h\nUnfreed memory: 10 bytes in 1 allocations\n")
	if len(fails) != 1 || fails[0].Symbol != "memory-leak" {
		t.Errorf("leak: %v", fails)
	}
}

func TestJudgeTestfixture(t *testing.T) {
	progress := "kcook_charat-1.4... Ok\nkcook_charat-2.0...\n"
	cases := []struct {
		name   string
		res    RunResult
		kind   Kind
		symbol string
	}{
		{
			"crash",
			RunResult{Name: "tf", ExitCode: -1, Signal: "segmentation fault", Duration: time.Second},
			KindCrash, "kcook_charat-2.0",
		},
		{"wall timeout", RunResult{Name: "tf", ExitCode: -1, TimedOut: true}, KindTimeout, "kcook_charat-2.0"},
		{"cpu limit", RunResult{Name: "tf", ExitCode: -1, Signal: "CPU time limit exceeded"}, KindTimeout, "kcook_charat-2.0"},
		{"script error", RunResult{Name: "tf", ExitCode: 1, Stderr: "invalid command name \"frob\""}, KindWrongResult, "kcook_charat-2.0"},
		{"infra", RunResult{Name: "tf", ExitCode: -1, Err: errFake}, KindInfra, ""},
		{"missing script", RunResult{
			Name: "tf", ExitCode: 1,
			Stderr: `/b/testfixture: couldn't read file "/t/test/tester.tcl": no such file or directory`,
		}, KindInfra, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, fails := JudgeTestfixture("kcook_charat.test", c.res, progress)
			if len(fails) == 0 {
				t.Fatal("no failure")
			}
			f := fails[len(fails)-1]
			if f.Kind != c.kind || f.Symbol != c.symbol {
				t.Errorf("got %s [%s], want %s [%s]: %s", f.Kind, f.Symbol, c.kind, c.symbol, f.Message)
			}
		})
	}
	sum, fails := JudgeTestfixture("test/func3.test", RunResult{Stdout: tfPass, Duration: time.Second}, "")
	if len(fails) != 0 || sum.Tests != 40 {
		t.Errorf("pass: %+v %v", sum, fails)
	}
}

type fakeErr struct{}

func (fakeErr) Error() string { return "fake" }

var errFake = fakeErr{}

func TestTestfixtureStageIsOptional(t *testing.T) {
	in := Input{WS: engine.Workspace{Src: t.TempDir(), Build: t.TempDir()}}
	noTcl := EnvReport{Tools: []Tool{
		{Name: "cc", Found: true},
		{Name: "make", Found: true},
		{Name: "tclsh", Hint: "install tcl"},
		{Name: "tcl.h", Hint: "install tcl-dev"},
	}}
	p := &Pipeline{Engine: sqlite.Adapter{}, Env: &noTcl}
	r := p.testfixture(context.Background(), NewRunner(), NewRunner(), &noTcl, in)
	if r.Status != StatusSkip || !strings.Contains(r.Reason, "tclsh not found") {
		t.Errorf("missing tcl: %+v", r)
	}

	withTcl := EnvReport{Tools: []Tool{
		{Name: "cc", Found: true},
		{Name: "make", Found: true},
		{Name: "tclsh", Found: true},
		{Name: "tcl.h", Found: true},
	}}
	p = &Pipeline{Engine: sqlite.Adapter{}, Env: &withTcl, Testfixture: TestfixtureOptions{Disabled: true}}
	r = p.testfixture(context.Background(), NewRunner(), NewRunner(), &withTcl, in)
	if r.Status != StatusSkip || !strings.Contains(r.Reason, "disabled") {
		t.Errorf("disabled: %+v", r)
	}

	p.Testfixture.Disabled = false
	r = p.testfixture(context.Background(), NewRunner(), NewRunner(), &withTcl, in)
	if r.Status != StatusSkip || !strings.Contains(r.Reason, "not a buildable SQLite tree") {
		t.Errorf("not a tree: %+v", r)
	}

	if !OptionalStage(StageTestfixture) || OptionalStage(StageSQL) {
		t.Error("only the testfixture stage is optional")
	}
}
