package synth

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Insertion struct {
	At    int
	Lines []string
	Unit  string
	What  string
}

type Span struct {
	Unit  string `json:"unit"`
	What  string `json:"what"`
	File  string `json:"file"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

var ErrNoAnchor = errors.New("synth: no anchor for the new code")

func splitFile(src []byte) ([]string, error) {
	if len(src) == 0 {
		return nil, nil
	}
	if src[len(src)-1] != '\n' {
		return nil, errors.New("synth: file does not end in a newline")
	}
	return strings.Split(string(src[:len(src)-1]), "\n"), nil
}

func planInsertions(src []byte, u Unit, anchor *Sibling, c Code) ([]Insertion, error) {
	lines, err := splitFile(src)
	if err != nil {
		return nil, err
	}
	var out []Insertion

	at := -1
	if anchor != nil && anchor.Callback != "" {
		if _, end, ok := findFunc(src, anchor.Callback); ok {
			at = end + 1
		}
	}
	tStart, tEnd, haveTable := findTable(src, u.Table)
	if at < 0 && haveTable {
		for i := tStart - 1; i >= 0; i-- {
			if lines[i] == "}" {
				at = i + 1
				break
			}
		}
	}
	if at < 0 {
		return nil, fmt.Errorf("%w: neither callback %q nor table %q found in %s", ErrNoAnchor, anchorName(anchor), u.Table, u.File)
	}
	code := append([]string{""}, strings.Split(c.Text(), "\n")...)
	out = append(out, Insertion{At: at, Lines: code, Unit: u.ID, What: "callback"})

	if c.Registration != "" {
		if !haveTable {
			return nil, fmt.Errorf("%w: FuncDef table %q not found in %s", ErrNoAnchor, u.Table, u.File)
		}
		rat, indent := -1, "    "
		if anchor != nil && anchor.Registration != "" {
			if macro, args, ok := ParseRow(anchor.Registration); ok && len(args) > 0 {
				re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(macro) + `\s*\(\s*` + regexp.QuoteMeta(args[0]) + `\s*,`)
				for i := tStart; i <= tEnd; i++ {
					if re.MatchString(lines[i]) {
						rat, indent = i+1, leadingSpace(lines[i])
					}
				}
			}
		}
		if rat < 0 {
			rat = tEnd
		}
		out = append(out, Insertion{At: rat, Lines: []string{indent + strings.TrimSpace(c.Registration)}, Unit: u.ID, What: "registration"})
	}
	return out, nil
}

func anchorName(s *Sibling) string {
	if s == nil {
		return ""
	}
	return s.Callback
}

func leadingSpace(s string) string { return s[:len(s)-len(strings.TrimLeft(s, " \t"))] }

func ParseRow(row string) (macro string, args []string, ok bool) {
	row = strings.TrimSpace(row)
	lp, rp := strings.IndexByte(row, '('), strings.LastIndexByte(row, ')')
	if lp <= 0 || rp < lp {
		return "", nil, false
	}
	macro = strings.TrimSpace(row[:lp])
	depth, start := 0, lp+1
	for i := lp + 1; i < rp; i++ {
		switch row[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(row[start:i]))
				start = i + 1
			}
		}
	}
	args = append(args, strings.TrimSpace(row[start:rp]))
	return macro, args, true
}

func UnifiedDiff(file string, src []byte, ins []Insertion) (string, []Span, error) {
	lines, err := splitFile(src)
	if err != nil {
		return "", nil, err
	}
	if len(ins) == 0 {
		return "", nil, nil
	}
	ins = slices.Clone(ins)
	slices.SortStableFunc(ins, func(a, b Insertion) int { return cmp.Compare(a.At, b.At) })
	for _, x := range ins {
		if x.At < 0 || x.At > len(lines) {
			return "", nil, fmt.Errorf("synth: insertion at line %d outside %s (%d lines)", x.At, file, len(lines))
		}
	}

	const ctx = 3
	var groups [][]Insertion
	for _, x := range ins {
		if n := len(groups); n > 0 && x.At-groups[n-1][len(groups[n-1])-1].At <= 2*ctx {
			groups[n-1] = append(groups[n-1], x)
			continue
		}
		groups = append(groups, []Insertion{x})
	}

	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", file, file, file, file)
	var spans []Span
	offset := 0
	for _, g := range groups {
		start := max(0, g[0].At-ctx)
		end := min(len(lines), g[len(g)-1].At+ctx)
		var body []string
		added := 0
		newLine := start + offset + 1
		k := 0
		for i := start; i <= end; i++ {
			for k < len(g) && g[k].At == i {
				first := newLine
				for _, l := range g[k].Lines {
					body = append(body, "+"+l)
					newLine++
					added++
				}
				spans = append(spans, Span{Unit: g[k].Unit, What: g[k].What, File: file, Start: first, End: newLine - 1})
				k++
			}
			if i < end {
				body = append(body, " "+lines[i])
				newLine++
			}
		}
		oldLen := end - start
		oldStart := start + 1
		if oldLen == 0 {
			oldStart = start
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldLen, start+offset+1, oldLen+added)
		for _, l := range body {
			b.WriteString(l)
			b.WriteByte('\n')
		}
		offset += added
	}
	return b.String(), spans, nil
}

var hunkRE = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$`)

func ReverseDiff(diff string) (string, error) {
	if strings.TrimSpace(diff) == "" {
		return "", nil
	}
	var out bytes.Buffer
	lines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case strings.HasPrefix(l, "diff --git "):
			out.WriteString(l + "\n")
		case strings.HasPrefix(l, "--- ") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "+++ "):
			oldName, newName := strings.TrimPrefix(l, "--- "), strings.TrimPrefix(lines[i+1], "+++ ")
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", swapPrefix(newName, "b/", "a/"), swapPrefix(oldName, "a/", "b/"))
			i++
		case strings.HasPrefix(l, "@@"):
			m := hunkRE.FindStringSubmatch(l)
			if m == nil {
				return "", fmt.Errorf("synth: bad hunk header %q", l)
			}
			fmt.Fprintf(&out, "@@ -%s,%s +%s,%s @@%s\n", m[3], orOne(m[4]), m[1], orOne(m[2]), m[5])
		case strings.HasPrefix(l, "+"):
			out.WriteString("-" + l[1:] + "\n")
		case strings.HasPrefix(l, "-"):
			out.WriteString("+" + l[1:] + "\n")
		default:
			out.WriteString(l + "\n")
		}
	}
	return out.String(), nil
}

func orOne(s string) string {
	if s == "" {
		return "1"
	}
	return s
}

func swapPrefix(name, from, to string) string {
	if after, ok := strings.CutPrefix(name, from); ok {
		return to + after
	}
	return name
}

func DiffStats(diff string) (added, removed int) {
	for l := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return added, removed
}

func skipNonCode(src []byte, i int) int {
	n := len(src)
	switch {
	case i+1 < n && src[i] == '/' && src[i+1] == '*':
		if j := bytes.Index(src[i+2:], []byte("*/")); j >= 0 {
			return i + 2 + j + 2
		}
		return n
	case i+1 < n && src[i] == '/' && src[i+1] == '/':
		if j := bytes.IndexByte(src[i:], '\n'); j >= 0 {
			return i + j
		}
		return n
	case src[i] == '"' || src[i] == '\'':
		q := src[i]
		for j := i + 1; j < n; j++ {
			switch src[j] {
			case '\\':
				j++
			case q:
				return j + 1
			case '\n':
				return j
			}
		}
		return n
	}
	return i
}

func matchClose(src []byte, open int) (int, bool) {
	o := src[open]
	c := map[byte]byte{'(': ')', '{': '}', '[': ']'}[o]
	depth := 0
	for i := open; i < len(src); {
		if j := skipNonCode(src, i); j != i {
			i = j
			continue
		}
		switch src[i] {
		case o:
			depth++
		case c:
			depth--
			if depth == 0 {
				return i, true
			}
		}
		i++
	}
	return 0, false
}

func lineOf(src []byte, off int) int { return bytes.Count(src[:off], []byte("\n")) }

func findFunc(src []byte, name string) (startLine, endLine int, ok bool) {
	q := regexp.QuoteMeta(name)
	re := regexp.MustCompile(`(?m)^[A-Za-z_][A-Za-z0-9_ \t\*]*\b` + q + `[ \t]*\(|(?m)^` + q + `[ \t]*\(`)
	for _, m := range re.FindAllIndex(src, -1) {
		closeParen, ok := matchClose(src, m[1]-1)
		if !ok {
			continue
		}
		k := closeParen + 1
		for k < len(src) {
			if j := skipNonCode(src, k); j != k {
				k = j
				continue
			}
			if src[k] == ' ' || src[k] == '\t' || src[k] == '\n' || src[k] == '\r' {
				k++
				continue
			}
			break
		}
		if k >= len(src) || src[k] != '{' {
			continue
		}
		end, ok := matchClose(src, k)
		if !ok {
			continue
		}
		start := lineOf(src, m[0])
		if bytes.HasPrefix(src[m[0]:], []byte(name)) && start > 0 {
			start--
		}
		return start, lineOf(src, end), true
	}
	return 0, 0, false
}

func findTable(src []byte, table string) (startLine, endLine int, ok bool) {
	if table == "" {
		return 0, 0, false
	}
	re := regexp.MustCompile(`(?m)^[ \t]*(?:static[ \t]+)?(?:const[ \t]+)?FuncDef[ \t]+` + regexp.QuoteMeta(table) + `[ \t]*\[[^\]]*\][ \t]*=[ \t]*\{`)
	m := re.FindIndex(src)
	if m == nil {
		return 0, 0, false
	}
	end, ok := matchClose(src, m[1]-1)
	if !ok {
		return 0, 0, false
	}
	return lineOf(src, m[0]), lineOf(src, end), true
}
