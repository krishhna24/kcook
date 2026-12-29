package agent

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

const (
	KindFormat validate.Kind = "format"
	KindApply  validate.Kind = "apply"
)

const StageSynthesis validate.Stage = "synthesis"

type Outcome struct {
	Report      validate.Report `json:"-"`
	Passed      bool            `json:"passed"`
	Class       validate.Kind   `json:"class,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Summary     string          `json:"summary"`
}

func passed(rep validate.Report, maxLevel validate.Level) bool {
	if len(rep.Failures()) > 0 || rep.Verdict == validate.VerdictFail || len(rep.Stages) == 0 {
		return false
	}
	for _, s := range rep.Stages {
		if s.Level > maxLevel || validate.OptionalStage(s.Stage) {
			continue
		}
		if s.Status != validate.StatusPass {
			return false
		}
	}
	return true
}

func classify(rep validate.Report, maxLevel validate.Level) Outcome {
	o := Outcome{Report: rep, Passed: passed(rep, maxLevel)}
	fs := rep.Failures()
	if len(fs) == 0 {
		o.Summary = fmt.Sprintf("verdict %s, no failures", rep.Verdict)
		if !o.Passed {
			o.Class = validate.KindInfra
			o.Fingerprint = "infra:incomplete"
			o.Summary = "validation incomplete: " + skipped(rep, maxLevel)
		}
		return o
	}
	o.Class = fs[0].Kind
	var keys []string
	for _, f := range fs {
		if f.Kind != o.Class {
			continue
		}
		k := f.Symbol
		if k == "" {
			k = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	o.Fingerprint = string(o.Class) + ":" + strings.Join(slices.Compact(keys), ",")
	o.Summary = fmt.Sprintf("%d failure(s), first %s", len(fs), fs[0])
	return o
}

func skipped(rep validate.Report, maxLevel validate.Level) string {
	var parts []string
	for _, s := range rep.Stages {
		if s.Level <= maxLevel && !validate.OptionalStage(s.Stage) && s.Status != validate.StatusPass {
			parts = append(parts, fmt.Sprintf("%s %s (%s)", s.Stage, s.Status, s.Reason))
		}
	}
	return strings.Join(parts, "; ")
}

func syntheticReport(kind validate.Kind, msg string) validate.Report {
	f := validate.Failure{Stage: StageSynthesis, Kind: kind, Message: msg}
	return validate.Report{Verdict: validate.VerdictFail, Stages: []validate.StageResult{{
		Stage: StageSynthesis, Status: validate.StatusFail, Failures: []validate.Failure{f},
	}}}
}

var gotWantRE = regexp.MustCompile(`got ("(?:[^"\\]|\\.)*"), want ("(?:[^"\\]|\\.)*")$`)

func rowsFor(fs []validate.Failure, cases []validate.SQLCase) []synth.Row {
	byName := map[string]validate.SQLCase{}
	for _, c := range cases {
		byName[c.Name] = c
		if c.Name == "" {
			byName[c.SQL] = c
		}
	}
	var rows []synth.Row
	for _, f := range fs {
		c, ok := byName[f.Symbol]
		if !ok {
			continue
		}
		want := c.Want
		if c.WantError != "" {
			want = "error containing " + strconv.Quote(c.WantError)
		}
		got := ""
		switch f.Kind {
		case validate.KindWrongResult:
			if m := gotWantRE.FindStringSubmatch(f.Message); m != nil {
				g, err := strconv.Unquote(m[1])
				if err != nil {
					g = m[1]
				}
				got = g
			} else {
				got = f.Message
			}
		case validate.KindCrash, validate.KindTimeout, validate.KindSanitizer:
			got = string(f.Kind) + ": " + f.Message
		default:
			got = "error: " + f.Message
		}
		rows = append(rows, synth.Row{Input: c.SQL, Expected: want, Got: got})
	}
	return rows
}

var quotedIdentRE = regexp.MustCompile(`['‘’"]([A-Za-z_][A-Za-z0-9_]*)['‘’"]`)

var compileKinds = map[validate.Kind]bool{
	validate.KindSyntax: true, validate.KindCompileError: true,
	validate.KindTypeMismatch: true, validate.KindBuildError: true, validate.KindLinkError: true,
	validate.KindRedefinition: true, validate.KindUndeclared: true, validate.KindSanitizer: true,
}

func buildFeedback(o Outcome, cases []validate.SQLCase, decls *IndexDeclarations, brief *synth.Brief, unit synth.Unit) *synth.Feedback {
	fb := &synth.Feedback{}
	fs := o.Report.Failures()
	for i, f := range fs {
		if i == 8 {
			fb.Failures = append(fb.Failures, synth.FailureLine{Message: fmt.Sprintf("... and %d more", len(fs)-i)})
			break
		}
		loc := f.Symbol
		if f.File != "" {
			loc = f.File
			if f.Line > 0 {
				loc += ":" + strconv.Itoa(f.Line)
			}
		}
		line := synth.FailureLine{Stage: string(f.Stage), Kind: string(f.Kind), Location: loc, Message: f.Message}
		if compileKinds[f.Kind] && f.Raw != "" {
			line.Raw = clip(f.Raw, 12, 1500)
		}
		fb.Failures = append(fb.Failures, line)
	}
	fb.Rows = rowsFor(fs, cases)

	seen := map[string]bool{}
	addDecls := func(name string) bool {
		if decls == nil || name == "" || seen[name] {
			return false
		}
		seen[name] = true
		ds := decls.Lookup(name)
		fb.Decls = append(fb.Decls, ds...)
		return len(ds) > 0
	}
	switch o.Class {
	case validate.KindUndeclared:
		var unknown []string
		for _, f := range fs {
			if f.Kind != validate.KindUndeclared || f.Symbol == "" {
				continue
			}
			if !addDecls(f.Symbol) && decls != nil {
				unknown = append(unknown, f.Symbol)
				fb.Suggestions = append(fb.Suggestions, decls.Similar(f.Symbol, 5)...)
			}
		}
		if len(unknown) > 0 {
			fb.Note = "These names are not declared anywhere in this tree: " + strings.Join(dedupUnsorted(unknown), ", ") +
				". Use declared functions and macros only."
		} else {
			fb.Note = "The names exist but are not visible where you used them; check their declarations below."
		}
		fb.Suggestions = dedupUnsorted(fb.Suggestions)
	case validate.KindTypeMismatch:
		for _, f := range fs {
			for _, m := range quotedIdentRE.FindAllStringSubmatch(f.Message, -1) {
				addDecls(m[1])
			}
		}
	case validate.KindRegistrationMissing:
		var rows []string
		for _, s := range brief.Siblings {
			if s.Registration != "" && len(rows) < 3 {
				rows = append(rows, s.Registration)
			}
		}
		fb.Note = fmt.Sprintf("The SQL function is not registered. The registration row must name %s and go in table %s; rows of related functions: %s",
			unit.Callback, unit.Table, strings.Join(rows, " | "))
	case validate.KindWrongResult, validate.KindSQLError:
		fb.Note = "The code compiles but returns wrong values for the inputs below. Fix the logic for these rows; the other examples must keep passing."
	case validate.KindCrash, validate.KindTimeout, validate.KindSanitizer:
		fb.Note = "The engine crashed, hung or hit a sanitizer on the inputs below. Look for NULL handling, out-of-bounds access and missing length checks."
	case validate.KindCompliance:
		fb.Note = "An engine convention is broken; follow the sibling functions' style (static callback, sqlite3_malloc/sqlite3_free, results via sqlite3_result_*)."
	case KindFormat:
		fb.Note = "Your reply could not be parsed. Use the fenced block format exactly."
	case KindApply:
		fb.Note = "Your code could not be placed into the file. Send a single self-contained callback, helpers and one registration row."
	}
	return fb
}

func dedupUnsorted(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func clip(s string, maxLines, maxBytes int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxBytes {
		out = out[len(out)-maxBytes:]
	}
	return out
}

type attemptRecord struct {
	Attempt int
	Round   int
	Mode    synth.Mode
	Outcome Outcome
	Rows    []synth.Row
}

func distill(hist []attemptRecord) string {
	var b strings.Builder
	rows := map[string]synth.Row{}
	var order []string
	for _, h := range hist {
		step := "fresh synthesis"
		if h.Round > 0 {
			step = fmt.Sprintf("repair round %d", h.Round)
		}
		fmt.Fprintf(&b, "- attempt %d, %s (%s mode): %s\n", h.Attempt, step, h.Mode, oneLine(h.Outcome.Summary, 240))
		for _, r := range h.Rows {
			if _, ok := rows[r.Input]; !ok {
				order = append(order, r.Input)
			}
			rows[r.Input] = r
		}
	}
	if len(order) > 0 {
		b.WriteString("Inputs that were answered wrongly at least once (input → expected / last got):\n")
		for i, in := range order {
			if i == 8 {
				break
			}
			r := rows[in]
			fmt.Fprintf(&b, "- `%s` → %s / %s\n", r.Input, r.Expected, oneLine(r.Got, 120))
		}
	}
	b.WriteString("Start over with a different approach rather than patching the previous code.")
	return b.String()
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

func lineDiff(before, after string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	const maxLines = 600
	if len(a) > maxLines {
		a = a[:maxLines]
	}
	if len(b) > maxLines {
		b = b[:maxLines]
	}
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out strings.Builder
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			i, j = i+1, j+1
		case j < m && (i >= n || lcs[i][j+1] >= lcs[i+1][j]):
			out.WriteString("+" + b[j] + "\n")
			j++
		default:
			out.WriteString("-" + a[i] + "\n")
			i++
		}
	}
	return out.String()
}
