package sqlite

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

type layout struct {
	nArg      int
	callbacks map[string]int
	fixed     map[string]string
	pasted    map[string]string
}

func scalar(x int) layout { return layout{nArg: 1, callbacks: map[string]int{"xFunc": x}} }

var layouts = map[string]layout{
	"FUNCTION":          scalar(4),
	"VFUNCTION":         scalar(4),
	"SFUNCTION":         scalar(4),
	"DFUNCTION":         scalar(4),
	"PURE_DATE":         scalar(4),
	"STR_FUNCTION":      scalar(4),
	"FUNCTION2":         scalar(4),
	"MFUNCTION":         scalar(3),
	"INTERNAL_FUNCTION": scalar(2),
	"JFUNCTION":         scalar(7),
	"LIKEFUNC":          {nArg: 1, fixed: map[string]string{"xFunc": "likeFunc"}},
	"INLINE_FUNC":       {nArg: 1},
	"TEST_FUNC":         {nArg: 1},
	"WAGGREGATE": {nArg: 1, callbacks: map[string]int{
		"xStep": 4, "xFinal": 5, "xValue": 6, "xInverse": 7,
	}},
	"WINDOWFUNCALL": {nArg: 1, pasted: map[string]string{
		"xStep": "StepFunc", "xFinal": "FinalizeFunc", "xValue": "ValueFunc", "xInverse": "InvFunc",
	}},
	"WINDOWFUNCX": {
		nArg: 1, pasted: map[string]string{"xStep": "StepFunc", "xFinal": "ValueFunc", "xValue": "ValueFunc"},
		fixed: map[string]string{"xInverse": "noopStepFunc"},
	},
	"WINDOWFUNCNOOP": {nArg: 1, fixed: map[string]string{
		"xStep": "noopStepFunc", "xFinal": "noopValueFunc", "xValue": "noopValueFunc", "xInverse": "noopStepFunc",
	}},
}

type Adapter struct{}

func (Adapter) Name() string { return "sqlite" }

func (Adapter) Registrations(ix *index.Index) ([]engine.Registration, error) {
	p, err := index.NewParser()
	if err != nil {
		return nil, err
	}
	defer p.Close()

	var regs []engine.Registration
	for _, f := range ix.Files {
		if filepath.Ext(f.Path) != ".c" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(ix.Root, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f.Path, err)
		}
		if !bytes.Contains(src, []byte("FuncDef")) {
			continue
		}
		pf, err := p.Parse(f, src)
		if err != nil {
			return nil, err
		}
		guards := index.ScanGuards(src)
		regs = append(regs, tablesIn(pf, guards)...)
		pf.Close()
	}
	sort.Slice(regs, func(i, j int) bool {
		if regs[i].File != regs[j].File {
			return regs[i].File < regs[j].File
		}
		return regs[i].Line < regs[j].Line
	})
	return regs, nil
}

func tablesIn(pf *index.ParsedFile, guards index.GuardMap) []engine.Registration {
	var out []engine.Registration
	for _, h := range tableHeads(pf) {
		lo, hi, ok := initializerRange(pf.Src, h.afterHead)
		if !ok {
			continue
		}
		out = append(out, rowsInRange(pf, guards, h.name, pf.Tree.RootNode(), lo, hi)...)
	}
	return out
}

type tableHead struct {
	name      string
	afterHead uint
}

func tableHeads(pf *index.ParsedFile) []tableHead {
	var heads []tableHead
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		if n.Kind() == "declaration" || n.IsError() {
			sawType := false
			for i := range n.NamedChildCount() {
				c := n.NamedChild(i)
				if c.Kind() == "type_identifier" && pf.Text(c) == "FuncDef" {
					sawType = true
					continue
				}
				arr := c
				if c.Kind() == "init_declarator" {
					arr = c.ChildByFieldName("declarator")
				}
				if sawType && arr != nil && arr.Kind() == "array_declarator" {
					if d := arr.ChildByFieldName("declarator"); d != nil {
						heads = append(heads, tableHead{pf.Text(d), arr.EndByte()})
					}
				}
			}
		}
		for i := range n.NamedChildCount() {
			walk(n.NamedChild(i))
		}
	}
	walk(pf.Tree.RootNode())
	return heads
}

func initializerRange(src []byte, from uint) (uint, uint, bool) {
	i := int(from)
	for i < len(src) && src[i] != '{' {
		if src[i] == ';' {
			return 0, 0, false
		}
		i++
	}
	if i >= len(src) {
		return 0, 0, false
	}
	start, depth := i, 0
	for ; i < len(src); i++ {
		switch c := src[i]; {
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return 0, 0, false
			}
			i += end + 3
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return uint(start), uint(i + 1), true
			}
		}
	}
	return 0, 0, false
}

func rowsInRange(pf *index.ParsedFile, guards index.GuardMap, table string, n *sitter.Node, lo, hi uint) []engine.Registration {
	if n.EndByte() <= lo || n.StartByte() >= hi {
		return nil
	}
	if n.Kind() == "call_expression" && n.StartByte() >= lo {
		if fn := n.ChildByFieldName("function"); fn != nil {
			if lay, ok := layouts[pf.Text(fn)]; ok {
				return []engine.Registration{makeRow(pf, guards, table, pf.Text(fn), lay, n)}
			}
		}
	}
	var out []engine.Registration
	for i := range n.NamedChildCount() {
		out = append(out, rowsInRange(pf, guards, table, n.NamedChild(i), lo, hi)...)
	}
	return out
}

func makeRow(pf *index.ParsedFile, guards index.GuardMap, table, macro string, lay layout, call *sitter.Node) engine.Registration {
	var args []string
	if al := call.ChildByFieldName("arguments"); al != nil {
		for i := range al.NamedChildCount() {
			a := al.NamedChild(i)
			if a.Kind() == "comment" {
				continue
			}
			args = append(args, strings.Join(strings.Fields(pf.Text(a)), " "))
		}
	}
	line := index.Line(call)
	r := engine.Registration{
		Macro: macro, Table: table, File: pf.File.Path, Line: line,
		Args: args, Callbacks: map[string]string{}, Guards: guards.At(line),
	}
	if len(args) > 0 {
		r.SQLName = args[0]
	}
	if lay.nArg < len(args) {
		r.NArgRaw = args[lay.nArg]
		if n, err := strconv.Atoi(strings.ReplaceAll(r.NArgRaw, " ", "")); err == nil {
			r.NArg, r.NArgOK = n, true
		}
	}
	for role, i := range lay.callbacks {
		if i < len(args) && args[i] != "0" {
			r.Callbacks[role] = args[i]
		}
	}
	maps.Copy(r.Callbacks, lay.fixed)
	for role, suffix := range lay.pasted {
		r.Callbacks[role] = r.SQLName + suffix
		r.Derived = true
	}
	return r
}
