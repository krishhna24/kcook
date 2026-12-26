package clangref

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	ppMarker = regexp.MustCompile(`^#\s*(?:line\s+)?(\d+)\s+"((?:[^"\\]|\\.)*)"`)
	condDir  = regexp.MustCompile(`^\s*#\s*(ifdef|ifndef|if|elifdef|elifndef|elif|else|endif)\b`)
)

func inactiveRanges(ctx context.Context, clang, dir, file string, args []string, root string, mapf Mapper) (map[string][]Range, error) {
	cmd := exec.CommandContext(ctx, clang, append(append([]string{"-E", "-dD", "-w"}, args...), file)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	active := map[string]map[int]bool{}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	cur, line := "", 0
	var set map[int]bool
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) > 0 && b[0] == '#' {
			if m := ppMarker.FindSubmatch(b); m != nil {
				n, _ := strconv.Atoi(string(m[1]))
				name := strings.ReplaceAll(string(m[2]), `\\`, `\`)
				if name != cur {
					cur = name
					set = nil
					if p := mapf(name); p != "" && !filepath.IsAbs(p) && !strings.HasPrefix(p, "gen/") {
						if active[p] == nil {
							active[p] = map[int]bool{}
						}
						set = active[p]
					}
				}
				line = n
				continue
			}
		}
		if set != nil && len(bytes.TrimSpace(b)) > 0 {
			set[line] = true
		}
		line++
	}
	scanErr := sc.Err()
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("clangref: clang -E: %w\n%s", err, tail(stderr.String(), 2000))
	}
	if scanErr != nil {
		return nil, scanErr
	}
	res := map[string][]Range{}
	for p, set := range active {
		f, err := readSrcFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		res[p] = skippedBranches(f, set)
	}
	return res, nil
}

func skippedBranches(f *srcFile, active map[int]bool) []Range {
	var (
		starts  []int
		out     []Range
		comment bool
	)
	closeBranch := func(start, end int) {
		if end < start {
			return
		}
		for l := start; l <= end; l++ {
			if active[l] {
				return
			}
		}
		out = append(out, Range{start, end})
	}
	n := len(f.starts)
	for i := 1; i <= n; i++ {
		l := f.line(i)
		wasComment := comment
		comment = blockCommentState(l, comment)
		if wasComment {
			continue
		}
		m := condDir.FindSubmatch(l)
		if m == nil {
			continue
		}
		switch string(m[1]) {
		case "if", "ifdef", "ifndef":
			starts = append(starts, i+1)
		case "elif", "elifdef", "elifndef", "else":
			if k := len(starts) - 1; k >= 0 {
				closeBranch(starts[k], i-1)
				starts[k] = i + 1
			}
		case "endif":
			if k := len(starts) - 1; k >= 0 {
				closeBranch(starts[k], i-1)
				starts = starts[:k]
			}
		}
		for i < n && bytes.HasSuffix(bytes.TrimRight(l, " \t"), []byte("\\")) {
			i++
			l = f.line(i)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	var merged []Range
	for _, r := range out {
		if k := len(merged) - 1; k >= 0 && r.Start <= merged[k].End+1 {
			merged[k].End = max(merged[k].End, r.End)
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

func blockCommentState(l []byte, open bool) bool {
	for i := 0; i < len(l); i++ {
		if open {
			if l[i] == '*' && i+1 < len(l) && l[i+1] == '/' {
				open = false
				i++
			}
			continue
		}
		if l[i] == '/' && i+1 < len(l) {
			if l[i+1] == '/' {
				return false
			}
			if l[i+1] == '*' {
				open = true
				i++
			}
		}
	}
	return open
}
