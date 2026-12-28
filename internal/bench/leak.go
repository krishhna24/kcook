package bench

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

const (
	clsCode byte = iota
	clsComment
	clsString
)

func classBytes(src []byte) []byte {
	cls := make([]byte, len(src)+1)
	for i := 0; i < len(src); {
		j := skipNonCode(src, i)
		if j == i {
			i++
			continue
		}
		c := clsString
		if src[i] == '/' {
			c = clsComment
		}
		for k := i; k < j; k++ {
			cls[k] = c
		}
		i = j
	}
	return cls
}

var callAfterRe = regexp.MustCompile(`^[ \t]*\(`)

func findHits(f string, b []byte, terms []LeakTerm, allow []AllowRule) []Leak {
	lower := bytes.ToLower(b)
	var cls []byte
	var out []Leak
	for i := range terms {
		t := &terms[i]
		if !bytes.Contains(lower, []byte(strings.ToLower(t.Text))) {
			continue
		}
		for _, m := range t.regexp().FindAllIndex(b, -1) {
			ctx := "text"
			if isCFamily(f) {
				if cls == nil {
					cls = classBytes(b)
				}
				ctx = [...]string{"code", "comment", "string"}[cls[m[0]]]
			}
			txt := strings.TrimSpace(string(b[lineStart(b, m[0]):lineEnd(b, m[0])]))
			if len(txt) > 160 {
				txt = txt[:160]
			}
			end := m[0] + len(t.Text)
			lk := Leak{
				Path: f, Line: csrc.LineOf(b, m[0]), Term: t.Text, Kind: t.Kind, Generic: t.Generic,
				Call: t.Kind == TermSQLName && callAfterRe.Match(b[end:min(len(b), end+16)]), Context: ctx, Text: txt,
			}
			for _, r := range allow {
				if r.Match(lk) {
					lk.Allowed = r.Name
					break
				}
			}
			out = append(out, lk)
		}
	}
	return out
}

func describeHits(hs []Leak) string {
	seen := map[string]bool{}
	var parts []string
	for _, h := range hs {
		k := h.Kind + ":" + h.Term
		if !seen[k] {
			seen[k] = true
			parts = append(parts, k)
		}
	}
	return strings.Join(parts, ", ")
}

type Leak struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Term    string `json:"term"`
	Kind    string `json:"kind"`
	Generic bool   `json:"generic,omitempty"`
	Call    bool   `json:"call,omitempty"`
	Context string `json:"context"`
	Text    string `json:"text"`
	Allowed string `json:"allowed,omitempty"`
}

func (l Leak) String() string {
	s := fmt.Sprintf("%s:%d: %s %q (%s): %s", l.Path, l.Line, l.Kind, l.Term, l.Context, l.Text)
	if l.Allowed != "" {
		s += " [allowed: " + l.Allowed + "]"
	}
	return s
}

type AllowRule struct {
	Name  string
	Match func(l Leak) bool
}

var DefaultAllowlist = []AllowRule{
	{Name: "sql-call-usage", Match: func(l Leak) bool {
		return l.Kind == TermSQLName && l.Call && (l.Context == "string" || l.Context == "text") &&
			!isDocFile(l.Path) && !strings.HasSuffix(l.Path, ".test")
	}},
	{Name: "generic-name-in-code", Match: func(l Leak) bool {
		return l.Kind == TermSQLName && l.Generic && l.Context == "code"
	}},
}

type ExplicitAllow struct {
	Task, Path, Term, Context string
	Reason                    string
}

var SealAllowlist = []ExplicitAllow{
	{
		"masked-unixepoch", "src/date.c", "unixepoch", "string",
		"the 'unixepoch' date modifier (parseModifier), not the unixepoch() function",
	},
	{
		"masked-unixepoch", "src/shell.c.in", "unixepoch", "string",
		"shell SQL uses the 'unixepoch' modifier of datetime()",
	},
	{
		"masked-julianday", "src/date.c", "julianday", "string",
		"the 'julianday' date modifier (parseModifier), not the julianday() function",
	},
}

func AllowlistFor(taskID string) []AllowRule {
	out := append([]AllowRule(nil), DefaultAllowlist...)
	for _, e := range SealAllowlist {
		if e.Task != taskID {
			continue
		}
		out = append(out, AllowRule{Name: "explicit: " + e.Reason, Match: func(l Leak) bool {
			return l.Path == e.Path && l.Term == e.Term && l.Context == e.Context
		}})
	}
	return out
}

func Audit(sw *SealedWorkspace, allow []AllowRule) ([]Leak, error) {
	if allow == nil {
		allow = AllowlistFor(sw.TaskID)
	}
	var out []Leak
	err := filepath.WalkDir(sw.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if isBinary(b) {
			return nil
		}
		rel, _ := filepath.Rel(sw.Dir, p)
		out = append(out, findHits(filepath.ToSlash(rel), b, sw.Terms, allow)...)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Line < out[j].Line
	})
	return out, err
}

func Unallowed(ls []Leak) []Leak {
	var out []Leak
	for _, l := range ls {
		if l.Allowed == "" {
			out = append(out, l)
		}
	}
	return out
}
