package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type TaskFile struct {
	Path     string
	Content  []byte
	HoleLine int
	RegLine  int
}

type TreeView interface {
	TaskFile(ctx context.Context, t Task) (TaskFile, error)
}

type MaskedTree struct {
	Root     string
	Masked   bool
	Pristine string
}

func targetFile(t Task) string {
	if t.Mask != nil && t.Mask.File != "" {
		return t.Mask.File
	}
	switch t.Category {
	case "date":
		return "src/date.c"
	case "json":
		return "src/json.c"
	}
	return "src/func.c"
}

func (m MaskedTree) TaskFile(ctx context.Context, t Task) (TaskFile, error) {
	if err := ctx.Err(); err != nil {
		return TaskFile{}, err
	}
	rel := targetFile(t)
	b, err := os.ReadFile(filepath.Join(m.Root, filepath.FromSlash(rel)))
	if err != nil {
		return TaskFile{}, err
	}
	f := TaskFile{Path: rel, Content: b}
	if t.Mask == nil {
		f.RegLine = funcDefTableLine(b)
		return f, nil
	}
	orig := b
	if m.Masked {
		if m.Pristine == "" {
			f.RegLine = funcDefTableLine(b)
			return f, nil
		}
		if orig, err = os.ReadFile(filepath.Join(m.Pristine, filepath.FromSlash(rel))); err != nil {
			return TaskFile{}, err
		}
	}
	res, err := Mask(*t.Mask, orig, MaskRemove)
	if err != nil {
		return TaskFile{}, err
	}
	if !m.Masked {
		f.Content = res.Masked
	}
	f.HoleLine, f.RegLine = holeLines(res.Removals)
	if f.RegLine == 0 {
		f.RegLine = funcDefTableLine(f.Content)
	}
	return f, nil
}

func holeLines(rs []Removal) (hole, reg int) {
	for _, r := range rs {
		removed := 0
		for _, o := range rs {
			if o.EndLine < r.StartLine {
				removed += o.EndLine - o.StartLine + 1
			}
		}
		at := max(1, r.StartLine-removed)
		switch r.What {
		case "function":
			if hole == 0 || at < hole {
				hole = at
			}
		case "registration":
			if reg == 0 || at < reg {
				reg = at
			}
		}
	}
	return hole, reg
}

var funcDefTableRe = regexp.MustCompile(`(?m)^\s*(static\s+)?FuncDef\s+\w+\s*\[\]`)

func funcDefTableLine(src []byte) int {
	loc := funcDefTableRe.FindIndex(src)
	if loc == nil {
		return 0
	}
	return bytes.Count(src[:loc[0]], []byte("\n")) + 1
}

type Window struct {
	Before, After int
}

var DefaultWindow = Window{Before: 120, After: 60}

func (f TaskFile) Excerpt(w Window) string {
	lines := strings.SplitAfter(string(f.Content), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	type span struct{ lo, hi int }
	var spans []span
	for _, at := range []int{f.HoleLine, f.RegLine} {
		if at > 0 {
			spans = append(spans, span{max(1, at-w.Before), min(len(lines), at+w.After)})
		}
	}
	if len(spans) == 0 {
		spans = append(spans, span{1, min(len(lines), w.Before+w.After)})
	}
	if len(spans) == 2 && spans[1].lo < spans[0].lo {
		spans[0], spans[1] = spans[1], spans[0]
	}
	if len(spans) == 2 && spans[1].lo <= spans[0].hi+1 {
		spans = []span{{spans[0].lo, max(spans[0].hi, spans[1].hi)}}
	}
	var b strings.Builder
	for i, s := range spans {
		if i > 0 {
			b.WriteString("...\n")
		}
		for n := s.lo; n <= s.hi; n++ {
			fmt.Fprintf(&b, "%5d| %s", n, strings.TrimRight(lines[n-1], "\n")+"\n")
		}
	}
	return b.String()
}

func Spec(t Task) string {
	var b strings.Builder
	names := []string{t.SQLName}
	if t.Mask != nil {
		for _, r := range t.Mask.Registrations {
			if r != t.SQLName {
				names = append(names, r)
			}
		}
	}
	fmt.Fprintf(&b, "Task %s (%s, category %s).\n", t.ID, t.Kind, t.Category)
	switch t.Kind {
	case KindMissing:
		fmt.Fprintf(&b, "Add the SQL function %s to this SQLite tree. SQLite does not have it; it comes from %s.\n", t.SQLName, t.Source)
		if len(t.Registration) > 0 {
			fmt.Fprintf(&b, "Intended registration row: %s\n", strings.Join(t.Registration, "; "))
		}
		fmt.Fprintf(&b, "Semantics: %s\n", t.Semantics)
	default:
		fmt.Fprintf(&b, "This SQLite tree lacks the built-in SQL function(s) %s: their C implementation and their registration rows were removed. Re-create them with SQLite's documented behaviour, including NULL handling, every storage class and error messages, and register every name and arity.\n", strings.Join(names, ", "))
	}
	return b.String()
}

type Characterizer interface {
	Characterize(ctx context.Context, t Task, f TaskFile) (string, error)
}

type CharacterizerFunc func(ctx context.Context, t Task, f TaskFile) (string, error)

func (fn CharacterizerFunc) Characterize(ctx context.Context, t Task, f TaskFile) (string, error) {
	return fn(ctx, t, f)
}

type LLMBaseline struct {
	Client          llm.Client
	Model           string
	Tree            TreeView
	Characterizer   Characterizer
	MaxContextChars int
	Window          Window
	MaxTokens       int
	Effort          string
	Temperature     *float64
	Prices          llm.PriceTable
	Label           string
}

func NewDirect(c llm.Client, model string, tree TreeView) *LLMBaseline {
	return &LLMBaseline{Client: c, Model: model, Tree: tree}
}

func NewContext(c llm.Client, model string, tree TreeView, ch Characterizer) *LLMBaseline {
	return &LLMBaseline{Client: c, Model: model, Tree: tree, Characterizer: ch}
}

func (a *LLMBaseline) Name() string {
	switch {
	case a.Label != "":
		return a.Label
	case a.Characterizer != nil:
		return "context"
	}
	return "direct"
}

const baselineSystem = `You are an expert C programmer working on the SQLite source tree.
You implement SQL built-in functions the way SQLite's own code does: callbacks
taking (sqlite3_context*, int argc, sqlite3_value**), sqlite3_value_* and
sqlite3_result_* calls, and a row in the file's FuncDef table using the same
registration macros as the neighbouring functions.

Reply with exactly one unified diff in a fenced block that starts with
` + "```diff" + `, with paths a/<file> and b/<file> relative to the tree root (for
example --- a/src/func.c and +++ b/src/func.c). Hunk line numbers refer to the
numbered excerpt you are given. Change only what the task needs. No prose
outside the diff is needed.`

func (a *LLMBaseline) Prompt(ctx context.Context, t Task) (llm.Request, error) {
	if a.Tree == nil {
		return llm.Request{}, errors.New("bench: baseline has no tree")
	}
	f, err := a.Tree.TaskFile(ctx, t)
	if err != nil {
		return llm.Request{}, fmt.Errorf("task file: %w", err)
	}
	w := a.Window
	if w == (Window{}) {
		w = DefaultWindow
	}
	var b strings.Builder
	b.WriteString(Spec(t))
	if a.Characterizer != nil {
		rep, err := a.Characterizer.Characterize(ctx, t, f)
		if err != nil {
			return llm.Request{}, fmt.Errorf("characterize: %w", err)
		}
		limit := a.MaxContextChars
		if limit <= 0 {
			limit = 40000
		}
		if len(rep) > limit {
			rep = rep[:limit] + "\n[characterization truncated]\n"
		}
		b.WriteString("\n## Repository characterization\n\n" + strings.TrimSpace(rep) + "\n")
	}
	fmt.Fprintf(&b, "\n## %s (excerpt, %d lines in total)\n\n```c\n%s```\n", f.Path, bytes.Count(f.Content, []byte("\n")), f.Excerpt(w))
	maxTok := a.MaxTokens
	if maxTok <= 0 {
		maxTok = 8192
	}
	return llm.Request{
		Model:       a.Model,
		System:      baselineSystem,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: b.String()}},
		MaxTokens:   maxTok,
		Effort:      a.Effort,
		Temperature: a.Temperature,
	}, nil
}

func (a *LLMBaseline) Run(ctx context.Context, t Task) (at Attempt, err error) {
	start := time.Now()
	defer func() { at.WallTime = time.Since(start) }()
	if a.Client == nil {
		return at, errors.New("bench: baseline has no LLM client")
	}
	req, err := a.Prompt(ctx, t)
	if err != nil {
		return at, err
	}
	resp, err := a.Client.Complete(ctx, req)
	at.Tokens = Tokens{
		Input: int64(resp.Usage.InputTokens), Output: int64(resp.Usage.OutputTokens),
		CacheRead: int64(resp.Usage.CacheReadTokens), CacheWrite: int64(resp.Usage.CacheWriteTokens),
	}
	if p, perr := a.Prices.Lookup(a.Model); perr == nil {
		at.CostUSD = p.Cost(resp.Usage)
	}
	if err != nil {
		return at, fmt.Errorf("llm: %w", err)
	}
	at.Patch = ExtractPatch(resp.Content)
	switch {
	case at.Patch == "":
		at.Err = "reply contains no unified diff"
	case resp.StopReason == llm.StopMaxTokens:
		at.Err = "reply hit max_tokens; the diff may be truncated"
	}
	return at, nil
}

var fenceRe = regexp.MustCompile("(?s)```(?:diff|patch|udiff)[^\\n]*\\n(.*?)```")

func ExtractPatch(reply string) string {
	reply = strings.ReplaceAll(reply, "\r\n", "\n")
	var d string
	if m := fenceRe.FindStringSubmatch(reply); m != nil {
		d = m[1]
	} else {
		for _, start := range []string{"diff --git ", "--- "} {
			if strings.HasPrefix(reply, start) {
				d = reply
				break
			}
			if i := strings.Index(reply, "\n"+start); i >= 0 {
				d = reply[i+1:]
				break
			}
		}
	}
	if !strings.Contains(d, "\n+++ ") || !strings.Contains(d, "\n@@") {
		return ""
	}
	if !strings.HasSuffix(d, "\n") {
		d += "\n"
	}
	return d
}
