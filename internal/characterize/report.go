package characterize

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/index"
)

func WriteJSON(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func WriteMarkdown(w io.Writer, r *Report) error {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	req := r.Request

	p("# Characterization: %s\n\n", req.Name)
	p("`%s` · %s · engine %s · nArg %s\n\n", req.Signature.String(req.Name), req.Category, req.Engine, ints(req.NArgs))
	if req.Description != "" {
		for line := range strings.SplitSeq(req.Description, "\n") {
			p("> %s\n", line)
		}
		p("\n")
	}
	var facts []string
	if req.Hints.Macro != "" {
		facts = append(facts, "macro `"+req.Hints.Macro+"`")
	}
	if req.Hints.Table != "" {
		facts = append(facts, "table `"+req.Hints.Table+"`")
	}
	if len(facts) > 0 {
		p("Hints: %s.\n", strings.Join(facts, ", "))
	}
	if len(req.Mask) > 0 {
		p("Masked (evaluation mode): %s.\n", codeList(req.Mask))
	}
	if len(facts) > 0 || len(req.Mask) > 0 {
		p("\n")
	}

	if len(req.Examples) > 0 {
		p("## Examples\n\n| SQL | Expected |\n|---|---|\n")
		for _, e := range req.Examples {
			exp := "`" + cell(e.Expected) + "`"
			if e.Null {
				exp = "NULL"
			}
			p("| `%s` | %s |\n", cell(e.SQL), exp)
		}
		p("\n")
	}

	p("## Related functions (%d)\n\n", len(r.Related))
	if len(r.Related) == 0 {
		p("None found.\n\n")
	} else {
		p("| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |\n|---|---|---|---|---|---|---|---|\n")
		for i, rf := range r.Related {
			name := rf.SQLName
			if len(rf.Aliases) > 0 {
				name += " (" + strings.Join(rf.Aliases, ", ") + ")"
			}
			cb := rf.Registration.Primary()
			if len(rf.Missing) > 0 {
				cb += " (missing: " + strings.Join(rf.Missing, ", ") + ")"
			}
			reasons := make([]string, len(rf.Reasons))
			for j, x := range rf.Reasons {
				reasons[j] = string(x)
			}
			p("| %d | %s | %s | %s | %s | %s:%d | %d | %s |\n", i+1, name, rf.Registration.Macro, ints(rf.NArgs),
				cb, rf.Registration.File, rf.Registration.Line, rf.Score, strings.Join(reasons, ", "))
		}
		p("\n")
	}

	c := r.Context
	p("## Where it goes\n\n")
	if len(c.TargetFiles) == 0 {
		p("No candidate files.\n\n")
	} else {
		p("| File | Tables | Score |\n|---|---|---|\n")
		for _, t := range c.TargetFiles {
			p("| %s | %s | %d |\n", t.Path, strings.Join(t.Tables, ", "), t.Score)
		}
		p("\n")
	}
	p("Registration guards: %s\n", guardList(c.Guards.Registration))
	p("Callback guards: %s\n\n", guardList(c.Guards.Callback))

	budget := "unlimited"
	if c.Budget.MaxTokens > 0 {
		budget = strconv.Itoa(c.Budget.MaxTokens)
	}
	p("## Context (%d items, %d tokens, budget %s)\n\n", len(c.Items), c.Tokens, budget)
	if len(c.Items) > 0 {
		p("| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |\n|---|---|---|---|---|---|---|---|\n")
		for i, it := range c.Items {
			p("| %d | %s | %s | %s:%d | %d | %s | %.2f | %d |\n", i+1, it.Symbol.Kind, it.Symbol.Name,
				it.Symbol.File, it.Symbol.StartLine, it.Dist, strings.Join(it.UsedBy, ", "), it.Score, it.Tokens)
		}
		p("\n```c\n")
		for i, it := range c.Items {
			if i > 0 {
				p("\n")
			}
			p("// %s (%s:%d)\n%s\n", it.Symbol.Name, it.Symbol.File, it.Symbol.StartLine, it.Decl)
			if it.Body != "" {
				p("// body:\n%s\n", it.Body)
			}
		}
		p("```\n\n")
	}
	if len(c.Cut) > 0 {
		p("### Cut by budget (%d)\n\n| Kind | Name | Defined at | Score | Tokens |\n|---|---|---|---|---|\n", len(c.Cut))
		for _, it := range c.Cut {
			p("| %s | %s | %s:%d | %.2f | %d |\n", it.Symbol.Kind, it.Symbol.Name, it.Symbol.File, it.Symbol.StartLine, it.Score, it.Tokens)
		}
		p("\n")
	}
	if len(c.Scoped) > 0 {
		p("### Scope corrections (%d)\n\n| From | To | Verdict | Was | Now |\n|---|---|---|---|---|\n", len(c.Scoped))
		for _, n := range c.Scoped {
			now := n.NewFile
			if now == "" {
				now = "-"
			}
			p("| %s (%s) | %s | %s | %s | %s |\n", n.FromName, n.FromFile, n.ToName, n.Verdict, n.ToFile, now)
		}
		p("\n")
	}

	p("## Templates (%d)\n\n", len(r.Templates))
	for i, t := range r.Templates {
		p("### Template %d: %s (%d content lines)\n\n```\n%s\n```\n\n", i+1, strings.Join(t.Support, ", "),
			t.ContentLines, strings.Join(t.Lines, "\n"))
	}

	if rc := r.Recall; rc != nil {
		p("## Context recall\n\n")
		p("Recall %d/%d = %.3f · precision %d/%d = %.3f · F1 %.3f\n\n", rc.Hits, rc.Truth, rc.Recall, rc.Hits, rc.Context, rc.Precision, rc.F1)
		p("Missed: %s\n\n", r.symList(rc.Missed))
		p("Extra: %s\n", r.symList(rc.Extra))
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func (r *Report) symList(ids []index.SymbolID) string {
	if len(ids) == 0 {
		return "none"
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		if s, ok := r.names[id]; ok {
			parts[i] = fmt.Sprintf("`%s` (%s:%d)", s.Name, s.File, s.StartLine)
		} else {
			parts[i] = "`" + string(id) + "`"
		}
	}
	return strings.Join(parts, ", ")
}

func ints(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ", ")
}

func codeList(xs []string) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = "`" + x + "`"
	}
	return strings.Join(parts, ", ")
}

func guardList(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return codeList(xs)
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "|", `\|`)
}
