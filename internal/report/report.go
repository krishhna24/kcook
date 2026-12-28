package report

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/validate"
)

type Input struct {
	Log            *store.SessionLog
	Diff           string
	PriceTableDate string
}

type Summary struct {
	Steps        int
	FailedSteps  int
	USD          float64
	Unpriced     int
	Usage        llm.Usage
	Duration     time.Duration
	Elapsed      time.Duration
	FinalVerdict string
}

type ValidationGroup struct {
	Seq     int64
	At      time.Time
	Offset  time.Duration
	Verdict string
	Stages  []store.Validation
}

func groupVerdict(vs []store.Validation) string {
	v := "pass"
	for _, x := range vs {
		switch x.Verdict {
		case "fail":
			return "fail"
		case "pass":
		case "skip":
			if !validate.OptionalStage(validate.Stage(x.Stage)) {
				v = "incomplete"
			}
		default:
			v = "incomplete"
		}
	}
	return v
}

func Timeline(log *store.SessionLog) []ValidationGroup {
	at := map[int64]time.Time{}
	for _, s := range log.Steps {
		at[s.Seq] = s.CreatedAt
	}
	var out []ValidationGroup
	for _, v := range log.Validations {
		if n := len(out); n == 0 || out[n-1].Seq != v.Seq {
			t := at[v.Seq]
			out = append(out, ValidationGroup{Seq: v.Seq, At: t, Offset: t.Sub(log.Session.CreatedAt)})
		}
		g := &out[len(out)-1]
		g.Stages = append(g.Stages, v)
	}
	for i := range out {
		out[i].Verdict = groupVerdict(out[i].Stages)
	}
	return out
}

func Summarize(log *store.SessionLog) Summary {
	s := Summary{Steps: len(log.Steps), FinalVerdict: "none"}
	for _, st := range log.Steps {
		if st.Error != "" {
			s.FailedSteps++
		}
		if st.USD != nil {
			s.USD += *st.USD
		} else if isLLM(st) {
			s.Unpriced++
		}
		s.Usage = s.Usage.Add(st.Usage)
		s.Duration += st.Duration
	}
	if e := log.Session.EndedAt; e != nil {
		s.Elapsed = e.Sub(log.Session.CreatedAt)
	}
	if tl := Timeline(log); len(tl) > 0 {
		s.FinalVerdict = tl[len(tl)-1].Verdict
	}
	return s
}

var errNoLog = errors.New("report: no session log")

func ts(t time.Time) string {
	if t.IsZero() {
		return "–"
	}
	return t.UTC().Format("2006-01-02 15:04:05Z")
}

func dur(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

func offset(d time.Duration) string { return "+" + dur(d) }

func isLLM(st store.Step) bool { return st.Op == "llm" || st.Model != "" }

func stepCost(st store.Step) string {
	switch {
	case st.USD != nil:
		return fmt.Sprintf("$%.4f", *st.USD)
	case isLLM(st):
		return "unpriced"
	}
	return "–"
}

func totalUSD(s Summary) string {
	t := fmt.Sprintf("$%.4f", s.USD)
	if s.Unpriced > 0 {
		t = fmt.Sprintf("≥ %s (%d unpriced step(s))", t, s.Unpriced)
	}
	return t
}

func tokens(u llm.Usage) string {
	t := fmt.Sprintf("%d in / %d out", u.InputTokens, u.OutputTokens)
	if u.CacheReadTokens > 0 || u.CacheWriteTokens > 0 {
		t += fmt.Sprintf(" / %d cache read / %d cache write", u.CacheReadTokens, u.CacheWriteTokens)
	}
	return t
}

func ended(sess store.Session) string {
	if sess.EndedAt == nil {
		return "–"
	}
	return ts(*sess.EndedAt)
}

func shortKey(k string) string {
	if len(k) > 12 {
		return k[:12]
	}
	return k
}

func mdCell(s string) string {
	if s == "" {
		return "–"
	}
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\r\n", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

func fence(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

func detail(raw []byte) string {
	if string(raw) == "{}" {
		return ""
	}
	return string(raw)
}

func Markdown(in Input) (string, error) {
	if in.Log == nil {
		return "", errNoLog
	}
	log := in.Log
	sess := log.Session
	sum := Summarize(log)
	var b strings.Builder
	fmt.Fprintf(&b, "# kcook session %s\n\n", sess.ID)
	b.WriteString("| | |\n|---|---|\n")
	for _, kv := range [][2]string{
		{"Status", string(sess.Status)},
		{"Final verdict", sum.FinalVerdict},
		{"Repository", sess.RepoID},
		{"Branch", sess.Branch},
		{"Base commit", sess.BaseCommit},
		{"Workspace", sess.WorkspaceRoot},
		{"Started", ts(sess.CreatedAt)},
		{"Ended", ended(sess)},
		{"Elapsed", dur(sum.Elapsed)},
		{"Steps", fmt.Sprintf("%d (%d with errors)", sum.Steps, sum.FailedSteps)},
		{"Cost", totalUSD(sum)},
		{"Tokens", tokens(sum.Usage)},
		{"Price table date", cmp.Or(in.PriceTableDate, "not recorded")},
	} {
		fmt.Fprintf(&b, "| %s | %s |\n", kv[0], mdCell(kv[1]))
	}

	b.WriteString("\n## Steps\n\n")
	if len(log.Steps) == 0 {
		b.WriteString("No steps recorded.\n")
	} else {
		b.WriteString("| # | At | Op | Model | Tokens in/out | Cost | Duration | Cassette | Error |\n")
		b.WriteString("|---:|---|---|---|---:|---:|---:|---|---|\n")
		for _, st := range log.Steps {
			fmt.Fprintf(&b, "| %d | %s | %s | %s | %d/%d | %s | %s | %s | %s |\n",
				st.Seq, offset(st.CreatedAt.Sub(sess.CreatedAt)), mdCell(st.Op), mdCell(st.Model),
				st.Usage.InputTokens, st.Usage.OutputTokens, stepCost(st), dur(st.Duration),
				mdCell(shortKey(st.CassetteKey)), mdCell(st.Error))
		}
	}

	b.WriteString("\n## Validation timeline\n\n")
	tl := Timeline(log)
	if len(tl) == 0 {
		b.WriteString("Never validated.\n\n")
	}
	for _, g := range tl {
		fmt.Fprintf(&b, "### Step %d (%s): %s\n\n", g.Seq, offset(g.Offset), g.Verdict)
		b.WriteString("| Stage | Verdict | Kind | Detail |\n|---|---|---|---|\n")
		for _, v := range g.Stages {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", mdCell(v.Stage), mdCell(v.Verdict), mdCell(v.Kind), mdCell(detail(v.Detail)))
		}
		b.WriteString("\n")
	}

	b.WriteString("## Final diff\n\n")
	if strings.TrimSpace(in.Diff) == "" {
		b.WriteString("No changes.\n")
	} else {
		f := fence(in.Diff)
		fmt.Fprintf(&b, "%sdiff\n%s", f, in.Diff)
		if !strings.HasSuffix(in.Diff, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(f + "\n")
	}
	return b.String(), nil
}

//go:embed report.html.tmpl
var htmlSource string

var htmlTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"ts": ts, "dur": dur, "offset": offset, "cost": stepCost, "short": shortKey,
	"since":  func(t, base time.Time) time.Duration { return t.Sub(base) },
	"detail": detail,
}).Parse(htmlSource))

type diffLine struct{ Class, Text string }

func diffLines(d string) []diffLine {
	if strings.TrimSpace(d) == "" {
		return nil
	}
	var out []diffLine
	for l := range strings.SplitSeq(strings.TrimSuffix(d, "\n"), "\n") {
		c := "ctx"
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "diff "), strings.HasPrefix(l, "index "):
			c = "meta"
		case strings.HasPrefix(l, "@@"):
			c = "hunk"
		case strings.HasPrefix(l, "+"):
			c = "add"
		case strings.HasPrefix(l, "-"):
			c = "del"
		}
		out = append(out, diffLine{c, l})
	}
	return out
}

type htmlData struct {
	Session   store.Session
	Ended     string
	Summary   Summary
	Cost      string
	Tokens    string
	PriceDate string
	Steps     []store.Step
	Timeline  []ValidationGroup
	Diff      []diffLine
}

func HTML(in Input) (string, error) {
	if in.Log == nil {
		return "", errNoLog
	}
	sum := Summarize(in.Log)
	data := htmlData{
		Session: in.Log.Session, Ended: ended(in.Log.Session), Summary: sum,
		Cost: totalUSD(sum), Tokens: tokens(sum.Usage), PriceDate: cmp.Or(in.PriceTableDate, "not recorded"),
		Steps: in.Log.Steps, Timeline: Timeline(in.Log), Diff: diffLines(in.Diff),
	}
	var b bytes.Buffer
	if err := htmlTmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

func Write(dir string, in Input) error {
	md, err := Markdown(in)
	if err != nil {
		return err
	}
	h, err := HTML(in)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(md), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "report.html"), []byte(h), 0o644)
}
