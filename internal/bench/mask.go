package bench

import (
	"bytes"
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

type MaskMode string

const (
	MaskRemove MaskMode = "remove"
	MaskStub   MaskMode = "stub"
)

const StubBody = "{\n  /* KCOOK-MASKED: body removed for the benchmark */\n}"

type Removal struct {
	What      string `json:"what"`
	Name      string `json:"name"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type MaskResult struct {
	File     string    `json:"file"`
	Mode     MaskMode  `json:"mode"`
	Removals []Removal `json:"removals"`
	Masked   []byte    `json:"-"`
	Diff     string    `json:"diff"`
}

type edit struct {
	span Span
	repl string
	rem  Removal
}

func Mask(spec MaskSpec, src []byte, mode MaskMode) (*MaskResult, error) {
	if mode == "" {
		mode = MaskRemove
	}
	var edits []edit
	for _, cb := range spec.Callbacks {
		d, err := FindFunc(src, cb)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec.File, err)
		}
		switch mode {
		case MaskRemove:
			sp := Span{d.Doc.Start, d.Def.End}
			if d.Doc.Start == d.Doc.End {
				sp.Start = d.Def.Start
			}
			edits = append(edits, edit{span: sp, rem: Removal{What: "function", Name: cb}})
			for _, p := range findPrototypes(src, cb) {
				edits = append(edits, edit{span: p, rem: Removal{What: "prototype", Name: cb}})
			}
			re := regexp.MustCompile(`(?m)^[ \t]*#[ \t]*define[ \t]+` + regexp.QuoteMeta(cb) + `\b.*\n`)
			for _, m := range re.FindAllIndex(src, -1) {
				edits = append(edits, edit{span: Span{m[0], m[1]}, rem: Removal{What: "fallback-define", Name: cb}})
			}
		case MaskStub:
			edits = append(edits, edit{span: d.Body, repl: StubBody, rem: Removal{What: "body", Name: cb}})
		default:
			return nil, fmt.Errorf("unknown mask mode %q", mode)
		}
	}
	if mode == MaskRemove {
		for _, name := range spec.Registrations {
			regs := FindRegistrations(src, name)
			if len(regs) == 0 {
				return nil, fmt.Errorf("%s: no registration for %s", spec.File, name)
			}
			for _, r := range regs {
				edits = append(edits, edit{span: r.Span, rem: Removal{What: "registration", Name: name}})
			}
		}
	}
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.span.Start, b.span.Start) })
	for i := 1; i < len(edits); i++ {
		if edits[i].span.Start < edits[i-1].span.End {
			return nil, fmt.Errorf("%s: overlapping edits for %s and %s", spec.File, edits[i-1].rem.Name, edits[i].rem.Name)
		}
	}
	var out bytes.Buffer
	last := 0
	res := &MaskResult{File: spec.File, Mode: mode}
	for _, e := range edits {
		out.Write(src[last:e.span.Start])
		out.WriteString(e.repl)
		last = e.span.End
		e.rem.StartLine = csrc.LineOf(src, e.span.Start)
		e.rem.EndLine = csrc.LineOf(src, max(e.span.Start, e.span.End-1))
		res.Removals = append(res.Removals, e.rem)
	}
	out.Write(src[last:])
	res.Masked = out.Bytes()
	res.Diff = unifiedDiff(spec.File, src, edits)
	return res, nil
}

func findPrototypes(src []byte, name string) []Span {
	re := regexp.MustCompile(`(?m)^[ \t]*(static[ \t]+)?[A-Za-z_][A-Za-z0-9_ \t\*]*\b` + regexp.QuoteMeta(name) + `[ \t]*\(`)
	var out []Span
	for _, m := range re.FindAllIndex(src, -1) {
		cl, err := matchClose(src, m[1]-1)
		if err != nil {
			continue
		}
		k := cl
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\n') {
			k++
		}
		if k < len(src) && src[k] == ';' {
			out = append(out, Span{lineStart(src, m[0]+1), lineEnd(src, k)})
		}
	}
	return out
}

func Dangling(src []byte, names []string) []string {
	code := stripNonCode(string(src))
	var out []string
	for _, n := range names {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(n) + `\b`).MatchString(code) {
			out = append(out, n)
		}
	}
	return out
}

func unifiedDiff(file string, src []byte, edits []edit) string {
	lines := splitLines(src)
	type hunk struct {
		a0, a1 int
		add    []string
	}
	var hs []hunk
	for _, e := range edits {
		a0 := csrc.LineOf(src, e.span.Start) - 1
		a1 := csrc.LineOf(src, max(e.span.Start, e.span.End-1))
		startLine := lineStart(src, e.span.Start)
		endLine := lineEnd(src, max(e.span.Start, e.span.End-1))
		newText := string(src[startLine:e.span.Start]) + e.repl + string(src[e.span.End:endLine])
		var add []string
		if newText != "" {
			add = splitLines([]byte(newText))
		}
		hs = append(hs, hunk{a0, a1, add})
	}
	const ctx = 3
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", file, file)
	shift := 0
	for i := 0; i < len(hs); {
		j := i
		for j+1 < len(hs) && hs[j+1].a0-hs[j].a1 <= 2*ctx {
			j++
		}
		from := max(0, hs[i].a0-ctx)
		to := min(len(lines), hs[j].a1+ctx)
		var body strings.Builder
		oldN, newN := 0, 0
		pos := from
		for k := i; k <= j; k++ {
			for ; pos < hs[k].a0; pos++ {
				body.WriteString(" " + lines[pos])
				oldN++
				newN++
			}
			for ; pos < hs[k].a1; pos++ {
				body.WriteString("-" + lines[pos])
				oldN++
			}
			for _, l := range hs[k].add {
				body.WriteString("+" + l)
				newN++
			}
		}
		for ; pos < to; pos++ {
			body.WriteString(" " + lines[pos])
			oldN++
			newN++
		}
		newStart := from + 1 + shift
		if newN == 0 {
			newStart--
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", from+1, oldN, newStart, newN)
		b.WriteString(body.String())
		shift += newN - oldN
		i = j + 1
	}
	return b.String()
}

func splitLines(b []byte) []string {
	var out []string
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			out = append(out, string(b)+"\n\\ No newline at end of file\n")
			break
		}
		out = append(out, string(b[:i+1]))
		b = b[i+1:]
	}
	return out
}
