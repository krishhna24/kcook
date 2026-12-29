package mutate

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var hunkRe = regexp.MustCompile(`^@@ -(\d+),(\d+) \+(\d+),(\d+) @@`)

func applyUnified(src []byte, diff string) ([]byte, error) {
	lines := splitKeep(string(src))
	dl := splitKeep(diff)
	if len(dl) < 3 || !strings.HasPrefix(dl[0], "--- a/") || !strings.HasPrefix(dl[1], "+++ b/") {
		return nil, errors.New("bad header")
	}
	var out []string
	pos := 0
	for i := 2; i < len(dl); {
		m := hunkRe.FindStringSubmatch(dl[i])
		if m == nil {
			return nil, fmt.Errorf("bad hunk header %q", dl[i])
		}
		a0, _ := strconv.Atoi(m[1])
		aN, _ := strconv.Atoi(m[2])
		bN, _ := strconv.Atoi(m[4])
		if aN > 0 {
			a0--
		}
		out = append(out, lines[pos:a0]...)
		pos = a0
		i++
		gotA, gotB := 0, 0
		for ; i < len(dl) && !strings.HasPrefix(dl[i], "@@"); i++ {
			l := dl[i]
			switch l[0] {
			case ' ', '-':
				if pos >= len(lines) || lines[pos] != l[1:] {
					return nil, fmt.Errorf("line %d does not match %q", pos+1, l)
				}
				if l[0] == ' ' {
					out = append(out, l[1:])
					gotB++
				}
				pos++
				gotA++
			case '+':
				out = append(out, l[1:])
				gotB++
			default:
				return nil, fmt.Errorf("bad diff line %q", l)
			}
		}
		if gotA != aN || gotB != bN {
			return nil, fmt.Errorf("hunk counts %d,%d want %d,%d", gotA, gotB, aN, bN)
		}
	}
	out = append(out, lines[pos:]...)
	return []byte(strings.Join(out, "")), nil
}
