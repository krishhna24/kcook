package clangref

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

type srcFile struct {
	data   []byte
	starts []int
}

func newSrcFile(data []byte) *srcFile {
	f := &srcFile{data: data, starts: []int{0}}
	for i, c := range data {
		if c == '\n' && i+1 < len(data) {
			f.starts = append(f.starts, i+1)
		}
	}
	return f
}

func readSrcFile(path string) (*srcFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return newSrcFile(b), nil
}

func (f *srcFile) lineOf(off int) int { return sort.SearchInts(f.starts, off+1) }

func (f *srcFile) line(n int) []byte {
	if n < 1 || n > len(f.starts) {
		return nil
	}
	end := len(f.data)
	if n < len(f.starts) {
		end = f.starts[n] - 1
	}
	b := f.data[f.starts[n-1]:end]
	return bytes.TrimSuffix(b, []byte("\r"))
}

func (f *srcFile) token(off, n int) string {
	if off < 0 || off+n > len(f.data) || n <= 0 {
		return ""
	}
	t := string(f.data[off : off+n])
	if !csrc.IsIdent(t) {
		return ""
	}
	return t
}

type lineSeg struct {
	Phys int
	Name string
	Base int
}

var (
	lineDirective = regexp.MustCompile(`^\s*#\s*(?:line\s+)?(\d+)\s+"([^"]*)"`)
	defineLine    = regexp.MustCompile(`^\s*#\s*define\s+([A-Za-z_][A-Za-z0-9_]*)`)
)

type lineMap struct {
	main string
	segs []lineSeg
}

func buildLineMap(name string, f *srcFile) lineMap {
	lm := lineMap{main: name}
	for i := range f.starts {
		l := f.line(i + 1)
		if len(l) == 0 || bytes.IndexByte(l, '#') < 0 {
			continue
		}
		if m := lineDirective.FindSubmatch(l); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			lm.segs = append(lm.segs, lineSeg{Phys: i + 1, Name: string(m[2]), Base: n})
		}
	}
	return lm
}

func (lm lineMap) presumed(phys int) (string, int) {
	i := sort.Search(len(lm.segs), func(i int) bool { return lm.segs[i].Phys >= phys }) - 1
	if i < 0 {
		return lm.main, phys
	}
	s := lm.segs[i]
	return s.Name, s.Base + phys - s.Phys - 1
}

type macroDefs struct {
	byLine map[int]string
	first  map[string]int
}

func scanDefines(f *srcFile) macroDefs {
	md := macroDefs{byLine: map[int]string{}, first: map[string]int{}}
	n := len(f.starts)
	for i := 1; i <= n; i++ {
		l := f.line(i)
		if bytes.IndexByte(l, '#') < 0 {
			continue
		}
		m := defineLine.FindSubmatch(l)
		if m == nil {
			continue
		}
		name := string(m[1])
		if _, ok := md.first[name]; !ok {
			md.first[name] = i
		}
		md.byLine[i] = name
		for j := i; j < n && bytes.HasSuffix(bytes.TrimRight(f.line(j), " \t"), []byte("\\")); j++ {
			md.byLine[j+1] = name
		}
	}
	return md
}

func nameOffset(f *srcFile, line int, name string, colHint int) int {
	l := f.line(line)
	if l == nil {
		return -1
	}
	best, bestDist := -1, 1<<30
	for i := 0; ; {
		j := bytes.Index(l[i:], []byte(name))
		if j < 0 {
			break
		}
		p := i + j
		before := p == 0 || !csrc.IsIdentByte(l[p-1])
		after := p+len(name) >= len(l) || !csrc.IsIdentByte(l[p+len(name)])
		if before && after {
			if d := max(p-colHint, colHint-p); d < bestDist {
				best, bestDist = p, d
			}
		}
		i = p + 1
	}
	if best < 0 {
		return -1
	}
	return f.starts[line-1] + best
}

type Mapper func(name string) string

func dirMapper(root, dir string) Mapper {
	return func(name string) string {
		if name == "" || strings.HasPrefix(name, "<") {
			return ""
		}
		p := name
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		p = filepath.Clean(p)
		if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return p
	}
}

func qualTypeNames(qt string, visit func(name string, tag bool)) {
	tag := false
	for i := 0; i < len(qt); {
		if !csrc.IsIdentStart(qt[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(qt) && csrc.IsIdentByte(qt[j]) {
			j++
		}
		w := qt[i:j]
		i = j
		switch w {
		case "struct", "union", "enum":
			tag = true
			continue
		case "const", "volatile", "restrict", "unsigned", "signed", "int", "char", "short", "long",
			"float", "double", "void", "_Bool", "__attribute__", "__restrict", "_Atomic", "__int128":
			tag = false
			continue
		}
		visit(w, tag)
		tag = false
	}
}
