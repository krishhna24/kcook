package mutate

import (
	"fmt"
	"strings"
)

const diffContext = 3

func unifiedDiff(file string, src []byte, start, end int, repl string) string {
	lines := splitKeep(string(src))
	a0 := strings.Count(string(src[:start]), "\n")
	last := start
	if end > start {
		last = end - 1
	}
	a1 := strings.Count(string(src[:last]), "\n") + 1
	ls, le := lineStartOf(src, start), lineEndOf(src, last)
	newText := string(src[ls:start]) + repl + string(src[end:le])
	add := splitKeep(newText)

	from := max(0, a0-diffContext)
	to := min(len(lines), a1+diffContext)
	var body strings.Builder
	oldN, newN := 0, 0
	for i := from; i < a0; i++ {
		body.WriteString(" " + lines[i])
		oldN++
		newN++
	}
	for i := a0; i < a1; i++ {
		body.WriteString("-" + lines[i])
		oldN++
	}
	for _, l := range add {
		body.WriteString("+" + l)
		newN++
	}
	for i := a1; i < to; i++ {
		body.WriteString(" " + lines[i])
		oldN++
		newN++
	}
	newStart := from + 1
	if newN == 0 {
		newStart--
	}
	return fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n", file, file, from+1, oldN, newStart, newN) + body.String()
}

func splitKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s+"\n\\ No newline at end of file\n")
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}
