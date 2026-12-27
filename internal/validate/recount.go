package validate

import (
	"fmt"
	"regexp"
	"strings"
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$`)

func Recount(diff []byte) []byte {
	lines := strings.Split(string(diff), "\n")
	var out []string
	for i := 0; i < len(lines); {
		m := hunkHeader.FindStringSubmatch(lines[i])
		if m == nil {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && inHunk(lines[j]) {
			j++
		}
		body := lines[i+1 : j]
		for len(body) > 0 && body[len(body)-1] == "" {
			body = body[:len(body)-1]
		}
		old, nw := 0, 0
		fixed := make([]string, 0, len(body))
		for _, l := range body {
			if l == "" {
				l = " "
			}
			switch l[0] {
			case ' ':
				old++
				nw++
			case '-':
				old++
			case '+':
				nw++
			}
			fixed = append(fixed, l)
		}
		out = append(out, fmt.Sprintf("@@ -%s,%d +%s,%d @@%s", m[1], old, m[2], nw, m[3]))
		out = append(out, fixed...)
		i = j
	}
	s := strings.Join(out, "\n")
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s)
}

func inHunk(l string) bool {
	if l == "" {
		return true
	}
	if strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "+++ ") {
		return false
	}
	return strings.ContainsRune(" +-\\", rune(l[0]))
}
