package validate

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

type SQLCase struct {
	Name      string `json:"name"`
	SQL       string `json:"sql"`
	Want      string `json:"want"`
	WantError string `json:"want_error,omitempty"`
}

var noSuchFunctionRE = regexp.MustCompile(`no such function: (\w+)`)

func (p *Pipeline) sql(ctx context.Context, runner *Runner, in Input) StageResult {
	if len(in.Cases) == 0 {
		return skip(StageSQL, "no SQL cases")
	}
	root, err := os.MkdirTemp(runner.TempRoot, "kcook-sql-")
	if err != nil {
		return StageResult{Failures: []Failure{{Kind: KindInfra, Message: err.Error()}}}
	}
	defer removeTemp(root)

	limits := p.SQLLimits
	if limits == (Limits{}) {
		limits = DefaultSQLLimits
	}
	var st StageResult
	for i, c := range in.Cases {
		dir, err := os.MkdirTemp(root, fmt.Sprintf("case%03d-", i))
		if err != nil {
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: err.Error()})
			break
		}
		cmd, ok := p.Engine.SQLCommand(in.WS, dir, c.SQL)
		if !ok {
			return skip(StageSQL, "no built engine to run SQL with")
		}
		r := runner.WithLimits(limits).Bind([]string{in.WS.Src, in.WS.Build}, []string{dir})
		res := r.Run(ctx, cmd)
		st.Runs = append(st.Runs, res)
		if f, failed := judgeSQL(c, res); failed {
			st.Failures = append(st.Failures, f)
		}
	}
	return st
}

func judgeSQL(c SQLCase, res RunResult) (Failure, bool) {
	name := c.Name
	if name == "" {
		name = c.SQL
	}
	f := Failure{Symbol: name, Raw: strings.TrimSpace(res.Output())}
	switch {
	case res.Err != nil:
		f.Kind, f.Message = KindInfra, res.Err.Error()
		return f, true
	case res.TimedOut || res.Signal == "CPU time limit exceeded":
		f.Kind, f.Message = KindTimeout, fmt.Sprintf("%s: timed out (%s)", name, res.Duration.Round(time.Millisecond))
		return f, true
	case res.Signal != "":
		f.Kind, f.Message = KindCrash, fmt.Sprintf("%s: engine killed by signal: %s", name, res.Signal)
		return f, true
	}

	stderr := strings.TrimSpace(res.Stderr)
	if c.WantError != "" {
		if res.ExitCode != 0 && strings.Contains(stderr, c.WantError) {
			return Failure{}, false
		}
		f.Kind = KindWrongResult
		f.Message = fmt.Sprintf("%s: want error containing %q, got exit %d, stdout %q, stderr %q",
			name, c.WantError, res.ExitCode, strings.TrimSpace(res.Stdout), stderr)
		return f, true
	}
	if res.ExitCode != 0 || stderr != "" {
		f.Kind, f.Message = KindSQLError, fmt.Sprintf("%s: %s", name, firstLine(stderr))
		if m := noSuchFunctionRE.FindStringSubmatch(stderr); m != nil {
			f.Kind = KindRegistrationMissing
			f.Message = fmt.Sprintf("%s: function %s is not registered (no such function)", name, m[1])
		}
		return f, true
	}
	got, want := strings.TrimSpace(res.Stdout), strings.TrimSpace(c.Want)
	if got != want {
		f.Kind, f.Message = KindWrongResult, fmt.Sprintf("%s: got %q, want %q", name, got, want)
		return f, true
	}
	return Failure{}, false
}
