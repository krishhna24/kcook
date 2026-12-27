package validate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

const DefaultMaxTestFiles = 6

var DefaultTestLimits = Limits{CPU: 5 * time.Minute, AddressSpace: 4 << 30, FileSize: 1 << 30, NProc: 8192}

type TestfixtureOptions struct {
	Disabled bool
	MaxFiles int
	Limits   Limits
}

type TestfixtureSummary struct {
	File     string
	Errors   int
	Tests    int
	Failed   []string
	Duration time.Duration
}

func (s TestfixtureSummary) String() string {
	if s.Errors < 0 {
		return fmt.Sprintf("%s: no summary (%s)", s.File, s.Duration.Round(time.Millisecond))
	}
	return fmt.Sprintf("%s: %d errors out of %d tests (%s)", s.File, s.Errors, s.Tests, s.Duration.Round(time.Millisecond))
}

func (p *Pipeline) testfixture(ctx context.Context, runner, build *Runner, env *EnvReport, in Input) StageResult {
	opt := p.Testfixture
	if opt.Disabled {
		return skip(StageTestfixture, "disabled (Pipeline.Testfixture.Disabled)")
	}
	if ok, why := env.CanRun(StageTestfixture); !ok {
		return skip(StageTestfixture, why)
	}
	suite, ok := p.Engine.(engine.TestSuite)
	if !ok {
		return skip(StageTestfixture, "engine has no test suite")
	}
	steps, why := suite.HarnessSteps(in.WS)
	if len(steps) == 0 {
		return skip(StageTestfixture, why)
	}
	maxFiles := opt.MaxFiles
	if maxFiles == 0 {
		maxFiles = DefaultMaxTestFiles
	}
	var sel engine.TestSelection
	if maxFiles > 0 {
		sel = suite.SelectTests(in.WS, in.Base, in.Changed, maxFiles)
	}
	if len(sel.Files) == 0 && len(in.TclTests) == 0 {
		return skip(StageTestfixture, fmt.Sprintf("no relevant test files (keywords %v)", sel.Keywords))
	}

	var st StageResult
	st.Notes = append(st.Notes, fmt.Sprintf("selection: keywords %v; rule: %s", sel.Keywords, sel.Rule))
	start := time.Now()
	ok = runSteps(ctx, build, steps, []string{in.WS.Src, in.WS.Build}, KindBuildError, &st)
	st.Notes = append(st.Notes, fmt.Sprintf("harness build: %s", time.Since(start).Round(time.Millisecond)))
	if !ok {
		return st
	}

	root, err := os.MkdirTemp(runner.TempRoot, "kcook-tf-")
	if err != nil {
		st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: err.Error()})
		return st
	}
	defer removeTemp(root)
	limits := opt.Limits
	if limits == (Limits{}) {
		limits = DefaultTestLimits
	}

	type job struct{ label, path string }
	var jobs []job
	for _, t := range in.TclTests {
		jobs = append(jobs, job{filepath.Base(t), t})
	}
	for _, f := range sel.Files {
		jobs = append(jobs, job{f, filepath.Join(in.WS.Src, filepath.FromSlash(f))})
	}
	for i, j := range jobs {
		dir, err := os.MkdirTemp(root, fmt.Sprintf("t%02d-", i))
		if err != nil {
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: err.Error()})
			break
		}
		path := j.path
		if !strings.HasPrefix(path, in.WS.Src+string(filepath.Separator)) {
			b, err := os.ReadFile(path)
			if err == nil {
				path = filepath.Join(dir, filepath.Base(path))
				err = os.WriteFile(path, b, 0o644)
			}
			if err != nil {
				st.Failures = append(st.Failures, Failure{Kind: KindInfra, File: j.label, Message: err.Error()})
				continue
			}
		}
		cmd, progress := suite.TestCommand(in.WS, dir, path)
		r := runner.WithLimits(limits).Bind(in.readOnly(), []string{dir})
		res := r.Run(ctx, cmd)
		st.Runs = append(st.Runs, res)
		sum, fails := JudgeTestfixture(j.label, res, readTail(progress, 64<<10))
		st.Failures = append(st.Failures, fails...)
		st.Notes = append(st.Notes, sum.String())
		st.Tests = append(st.Tests, sum)
	}
	return st
}

func readTail(path string, n int64) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err == nil && fi.Size() > n {
		_, _ = f.Seek(fi.Size()-n, 0)
	}
	b := make([]byte, n)
	k, _ := f.Read(b)
	return string(b[:k])
}

var (
	tfSummaryRE  = regexp.MustCompile(`(?m)^(\d+) errors out of (\d+) tests`)
	tfKnownRE    = regexp.MustCompile(`(?m)^(\d+) new errors and (\d+) known errors\s+out of (\d+) tests`)
	tfExpectedRE = regexp.MustCompile(`^! (\S+) expected: (.*)$`)
	tfGotRE      = regexp.MustCompile(`^! (\S+) got: +(.*)$`)
	tfProgressRE = regexp.MustCompile(`^(\S+)\.\.\.(?: Ok| Omitted)?$`)
	tfFailListRE = regexp.MustCompile(`(?m)^!Failures on these tests:(.*)$`)
	tfLeakRE     = regexp.MustCompile(`(?m)^Unfreed memory: .*$`)
	tfNoScriptRE = regexp.MustCompile(`couldn't read file "[^"]*": no such file or directory`)
)

func ParseTestfixtureOutput(file, out string) (TestfixtureSummary, []Failure) {
	sum := TestfixtureSummary{File: file, Errors: -1}
	if m := tfSummaryRE.FindStringSubmatch(out); m != nil {
		sum.Errors, _ = strconv.Atoi(m[1])
		sum.Tests, _ = strconv.Atoi(m[2])
	} else if m := tfKnownRE.FindStringSubmatch(out); m != nil {
		sum.Errors, _ = strconv.Atoi(m[1])
		sum.Tests, _ = strconv.Atoi(m[3])
	}
	if m := tfFailListRE.FindStringSubmatch(out); m != nil {
		sum.Failed = strings.Fields(m[1])
	}

	var fails []Failure
	seen := map[string]bool{}
	expected := map[string]string{}
	last := ""
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		switch {
		case tfExpectedRE.MatchString(line):
			m := tfExpectedRE.FindStringSubmatch(line)
			expected[m[1]] = m[2]
		case tfGotRE.MatchString(line):
			m := tfGotRE.FindStringSubmatch(line)
			seen[m[1]] = true
			fails = append(fails, Failure{
				Kind: KindWrongResult, File: file, Symbol: m[1],
				Message: fmt.Sprintf("%s: expected %s, got %s", m[1], expected[m[1]], m[2]),
				Raw:     "! " + m[1] + " expected: " + expected[m[1]] + "\n" + line,
			})
		case strings.HasPrefix(line, "Error: "):
			msg := strings.TrimPrefix(line, "Error: ")
			f := Failure{
				Kind: KindWrongResult, File: file, Symbol: last,
				Message: fmt.Sprintf("%s: error: %s", last, msg), Raw: strings.Join(lines[max(0, i-1):min(len(lines), i+3)], "\n"),
			}
			if m := noSuchFunctionRE.FindStringSubmatch(msg); m != nil {
				f.Kind = KindRegistrationMissing
				f.Message = fmt.Sprintf("%s: function %s is not registered (no such function)", last, m[1])
			}
			seen[last] = true
			fails = append(fails, f)
		case tfProgressRE.MatchString(line):
			last = tfProgressRE.FindStringSubmatch(line)[1]
		}
	}
	for _, n := range sum.Failed {
		if !seen[n] {
			seen[n] = true
			fails = append(fails, Failure{
				Kind: KindWrongResult, File: file, Symbol: n,
				Message: n + ": failed (see output)",
			})
		}
	}
	if m := tfLeakRE.FindString(out); m != "" {
		fails = append(fails, Failure{Kind: KindWrongResult, File: file, Symbol: "memory-leak", Message: m})
	}
	if sum.Errors > 0 && len(fails) == 0 {
		fails = append(fails, Failure{
			Kind: KindWrongResult, File: file,
			Message: fmt.Sprintf("%d errors out of %d tests", sum.Errors, sum.Tests), Raw: tail(out, 30),
		})
	}
	return sum, fails
}

func lastTest(progress string) string {
	lines := strings.Split(strings.TrimRight(progress, "\n"), "\n")
	for _, line := range slices.Backward(lines) {
		l := strings.TrimRight(line, "\r")
		if j := strings.Index(l, "..."); j > 0 && !strings.ContainsAny(l[:j], " \t") {
			return l[:j]
		}
	}
	return ""
}

func JudgeTestfixture(file string, res RunResult, progress string) (TestfixtureSummary, []Failure) {
	out := res.Output()
	sum, fails := ParseTestfixtureOutput(file, out)
	sum.Duration = res.Duration
	running := lastTest(progress)
	if running == "" {
		running = lastTest(out)
	}
	at := ""
	if running != "" {
		at = " in the test after " + running + " (the last one logged)"
	}
	switch {
	case res.Err != nil:
		return sum, []Failure{{Kind: KindInfra, File: file, Message: fmt.Sprintf("%s: %v", res.Name, res.Err)}}
	case res.TimedOut || res.Signal == "CPU time limit exceeded":
		return sum, append(fails, Failure{
			Kind: KindTimeout, File: file, Symbol: running,
			Message: fmt.Sprintf("%s timed out after %s%s", file, res.Duration.Round(time.Millisecond), at),
			Raw:     tail(progress+"\n"+out, 20),
		})
	case res.Signal != "":
		return sum, append(fails, Failure{
			Kind: KindCrash, File: file, Symbol: running,
			Message: fmt.Sprintf("%s: testfixture killed by signal: %s%s", file, res.Signal, at),
			Raw:     tail(progress+"\n"+out, 20),
		})
	case res.ExitCode != 0 && len(fails) == 0 && tfNoScriptRE.MatchString(out):
		return sum, []Failure{{
			Kind: KindInfra, File: file,
			Message: fmt.Sprintf("%s: harness could not load a script: %s", file, tfNoScriptRE.FindString(out)),
		}}
	case res.ExitCode != 0 && len(fails) == 0:
		return sum, []Failure{{
			Kind: KindWrongResult, File: file, Symbol: running,
			Message: fmt.Sprintf("%s: exit status %d without a test failure%s: %s", file, res.ExitCode, at, firstLine(strings.TrimSpace(res.Stderr))),
			Raw:     tail(out, 30),
		}}
	}
	return sum, fails
}
