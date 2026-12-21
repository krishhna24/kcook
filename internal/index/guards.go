package index

import (
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

type GuardMap [][]string

func (g GuardMap) At(line int) []string {
	if line < 1 || line > len(g) {
		return nil
	}
	return g[line-1]
}

func ScanGuards(src []byte) GuardMap {
	lines := csrc.SplitLines(src)
	ds := collectDirectives(lines)
	skip := includeGuard(ds)

	g := make(GuardMap, len(lines))
	var stack []string
	next := 0
	for i := range lines {
		g[i] = snapshot(stack)

		if next >= len(ds) || ds[next].first != i {
			continue
		}
		d := ds[next]
		next++
		for j := d.first + 1; j <= d.last; j++ {
			g[j] = snapshot(stack)
		}
		if skip[d.first] {
			continue
		}
		switch d.kind {
		case "if", "ifdef":
			stack = append(stack, d.arg)
		case "ifndef":
			stack = append(stack, "!"+d.arg)
		case "elif":
			if len(stack) > 0 {
				stack[len(stack)-1] = d.arg
			}
		case "else":
			if len(stack) > 0 {
				stack[len(stack)-1] = negate(stack[len(stack)-1])
			}
		case "endif":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return g
}

type directive struct {
	first, last int
	kind        string
	arg         string
}

func collectDirectives(lines []string) []directive {
	var ds []directive
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "#") {
			continue
		}
		first := i
		text := lines[i]
		for {
			trimmed := strings.TrimRight(text, " \t\r")
			if !strings.HasSuffix(trimmed, "\\") || i+1 >= len(lines) {
				break
			}
			i++
			text = strings.TrimSuffix(trimmed, "\\") + " " + lines[i]
		}
		kind, arg := parseDirective(text)
		ds = append(ds, directive{first: first, last: i, kind: kind, arg: arg})
	}
	return ds
}

func parseDirective(text string) (kind, arg string) {
	t := strings.TrimSpace(text)
	t = strings.TrimLeft(strings.TrimPrefix(t, "#"), " \t")
	n := 0
	for n < len(t) && t[n] >= 'a' && t[n] <= 'z' {
		n++
	}
	kind, rest := t[:n], t[n:]
	if k := strings.Index(rest, "/*"); k >= 0 {
		rest = rest[:k]
	}
	if k := strings.Index(rest, "//"); k >= 0 {
		rest = rest[:k]
	}
	return kind, strings.Join(strings.Fields(rest), " ")
}

func includeGuard(ds []directive) map[int]bool {
	if len(ds) < 3 || ds[0].kind != "ifndef" || ds[1].kind != "define" {
		return nil
	}
	if name := strings.Fields(ds[1].arg); len(name) == 0 || name[0] != ds[0].arg {
		return nil
	}
	depth := 0
	for i, d := range ds {
		switch d.kind {
		case "if", "ifdef", "ifndef":
			depth++
		case "endif":
			depth--
			if depth == 0 {
				if i != len(ds)-1 {
					return nil
				}
				return map[int]bool{ds[0].first: true, d.first: true}
			}
		}
	}
	return nil
}

func negate(e string) string {
	if csrc.IsIdent(e) {
		return "!" + e
	}
	if rest, ok := strings.CutPrefix(e, "!"); ok && csrc.IsIdent(rest) {
		return rest
	}
	return "!(" + e + ")"
}

func snapshot(stack []string) []string {
	if len(stack) == 0 {
		return nil
	}
	return append([]string(nil), stack...)
}
