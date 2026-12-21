package index

import (
	"path"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

type Include struct {
	Path   string
	System bool
	Line   int
}

func ScanIncludes(src []byte) []Include {
	var out []Include
	for _, d := range collectDirectives(csrc.SplitLines(src)) {
		if d.kind != "include" || len(d.arg) < 2 {
			continue
		}
		var closer byte
		switch d.arg[0] {
		case '"':
			closer = '"'
		case '<':
			closer = '>'
		default:
			continue
		}
		end := strings.IndexByte(d.arg[1:], closer)
		if end <= 0 {
			continue
		}
		out = append(out, Include{Path: d.arg[1 : 1+end], System: closer == '>', Line: d.first + 1})
	}
	return out
}

type IncludeGraph struct {
	Edges   map[string][]string
	Missing map[string][]string
	tus     map[string]*TU
}

type TU struct {
	Visible  map[string]bool
	Complete bool
}

func BuildIncludeGraph(files []string, includes map[string][]Include, includeDirs []string) *IncludeGraph {
	g := &IncludeGraph{Edges: map[string][]string{}, Missing: map[string][]string{}, tus: map[string]*TU{}}
	exists := make(map[string]bool, len(files))
	for _, f := range files {
		exists[f] = true
	}
	byBase := map[string][]string{}
	for _, f := range files {
		byBase[path.Base(f)] = append(byBase[path.Base(f)], f)
	}
	inTree := func(p string) (string, bool) {
		p = path.Clean(p)
		if p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
			return "", false
		}
		return p, exists[p]
	}
	resolve := func(from string, inc Include) (string, bool) {
		if !inc.System {
			if p, ok := inTree(path.Join(path.Dir(from), inc.Path)); ok {
				return p, true
			}
		}
		for _, d := range includeDirs {
			if p, ok := inTree(path.Join(d, inc.Path)); ok {
				return p, true
			}
		}
		if inc.System {
			return "", false
		}
		want := path.Clean(inc.Path)
		best, bestLen := "", -1
		for _, f := range byBase[path.Base(want)] {
			if f != want && !strings.HasSuffix(f, "/"+want) {
				continue
			}
			if n := commonDirLen(from, f); n > bestLen || n == bestLen && f < best {
				best, bestLen = f, n
			}
		}
		return best, best != ""
	}

	names := make([]string, 0, len(includes))
	for f := range includes {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		seen := map[string]bool{}
		for _, inc := range includes[f] {
			p, ok := resolve(f, inc)
			switch {
			case ok && !seen[p] && p != f:
				seen[p] = true
				g.Edges[f] = append(g.Edges[f], p)
			case !ok && !inc.System:
				g.Missing[f] = append(g.Missing[f], inc.Path)
			}
		}
	}
	for _, f := range files {
		g.tus[f] = g.closure(f)
	}
	return g
}

func (g *IncludeGraph) TU(file string) *TU {
	if g == nil {
		return nil
	}
	return g.tus[file]
}

func (g *IncludeGraph) closure(f string) *TU {
	tu := &TU{Visible: map[string]bool{f: true}, Complete: true}
	queue := []string{f}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if len(g.Missing[x]) > 0 {
			tu.Complete = false
		}
		for _, y := range g.Edges[x] {
			if !tu.Visible[y] {
				tu.Visible[y] = true
				queue = append(queue, y)
			}
		}
	}
	return tu
}

func commonDirLen(a, b string) int {
	da, db := strings.Split(path.Dir(a), "/"), strings.Split(path.Dir(b), "/")
	n := 0
	for n < len(da) && n < len(db) && da[n] == db[n] {
		n++
	}
	return n
}
