package bench

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/krishhna24/kcook/internal/csrc"
)

const (
	sealManifestUUID = "0000000000000000000000000000000000000000000000000000000000000000\n"
	sealManifestTags = "branch trunk\ntag trunk\n"
)

var manifestDateRe = regexp.MustCompile(`(?m)^D (\d{4}-\d\d-\d\dT[0-9:.]+)$`)

var amalgamation = map[string]bool{"sqlite3.c": true, "sqlite3.h": true, "shell.c": true, "sqlite3ext.h": true, "sqlite3r.c": true, "sqlite3r.h": true}

var apiDefRe = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_ \t\*]*?)\b(sqlite3[A-Za-z0-9_]*)[ \t]*\(`)

func definedAPI(src []byte) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range apiDefRe.FindAllSubmatch(src, -1) {
		name := string(m[2])
		if seen[name] || bytes.Contains(m[1], []byte("static")) {
			continue
		}
		if _, err := FindFunc(src, name); err == nil {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func (sw *SealedWorkspace) act(a SealAction) { sw.Actions = append(sw.Actions, a) }

func (sw *SealedWorkspace) strip(ti *treeInfo) error {
	root := sw.Dir
	allow := AllowlistFor(sw.TaskID)
	var removed []string
	var shellCode string
	if b, err := os.ReadFile(filepath.Join(root, "src/shell.c.in")); err == nil {
		shellCode = stripNonCode(string(b))
	}
	remove := func(f, reason string) error {
		if ti.prot[f] == unlinkable {
			if b, err := os.ReadFile(filepath.Join(root, f)); err == nil {
				if sw.removedContent == nil {
					sw.removedContent = map[string][]byte{}
				}
				sw.removedContent[f] = b
			}
		}
		if err := os.Remove(filepath.Join(root, f)); err != nil {
			return err
		}
		sw.act(SealAction{Path: f, Action: "remove", Reason: reason})
		removed = append(removed, f)
		return nil
	}
	for _, f := range ti.files {
		p := filepath.Join(root, filepath.FromSlash(f))
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			tgt, _ := os.Readlink(p)
			abs := tgt
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(filepath.Dir(p), tgt)
			}
			if !under(abs, root) {
				if err := remove(f, "symlink points outside the sealed tree ("+tgt+")"); err != nil {
					return err
				}
			}
			continue
		}
		switch f {
		case "manifest":
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			date := "2000-01-01T00:00:00.000"
			if m := manifestDateRe.FindSubmatch(b); m != nil {
				date = string(m[1])
			}
			neutral := "C kcook\\ssealed\\stree\nD " + date + "\n"
			if err := os.WriteFile(p, []byte(neutral), 0o644); err != nil {
				return err
			}
			sw.act(SealAction{Path: f, Action: "replace", Reason: "fossil manifest names the check-in, its parent, its comment and every file hash; " +
				"replaced by a C+D card (the build hashes it for sqlite_source_id and reads the date)"})
			continue
		case "manifest.uuid":
			if err := os.WriteFile(p, []byte(sealManifestUUID), 0o644); err != nil {
				return err
			}
			sw.act(SealAction{Path: f, Action: "replace", Reason: "check-in hash; replaced by zeros (ext/fts5/tool/mkfts5c.tcl reads it)"})
			continue
		case "manifest.tags":
			if err := os.WriteFile(p, []byte(sealManifestTags), 0o644); err != nil {
				return err
			}
			sw.act(SealAction{Path: f, Action: "replace", Reason: "release tags of the check-in; replaced by trunk only (tool/mksqlite3h.tcl reads it)"})
			continue
		}
		if !strings.Contains(f, "/") && amalgamation[f] {
			if err := remove(f, "amalgamation / generated library source"); err != nil {
				return err
			}
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		prot := ti.prot[f]
		if isPrebuilt(f, b[:min(len(b), 4096)]) {
			if prot == core {
				return fmt.Errorf("seal: prebuilt binary %s is a build input", f)
			}
			if err := remove(f, "prebuilt binary or library"); err != nil {
				return err
			}
			continue
		}
		if isBinary(b) {
			continue
		}
		hits := findHits(f, b, sw.Terms, allow)
		if len(hits) == 0 {
			continue
		}
		var bad, badCode []Leak
		for _, h := range hits {
			if h.Allowed == "" {
				bad = append(bad, h)
				if h.Context != "comment" {
					badCode = append(badCode, h)
				}
			}
		}
		if len(bad) == 0 {
			continue
		}
		if prot != core {
			var reason string
			switch {
			case isDocFile(f):
				reason = "documentation mentions the function (" + describeHits(bad) + ")"
			case strings.HasSuffix(f, ".test"):
				reason = "test script uses the function (" + describeHits(bad) + ")"
			case len(badCode) > 0:
				reason = "names or implements the function outside comments (" + describeHits(badCode) + ")"
			}
			if reason != "" && prot == unlinkable {
				var used []string
				for _, fn := range definedAPI(b) {
					if !strings.HasSuffix(fn, "_init") && regexp.MustCompile(`\b`+fn+`\b`).MatchString(shellCode) {
						used = append(used, fn)
					}
				}
				if len(used) > 0 {
					sw.act(SealAction{Path: f, Action: "keep", Reason: "INCLUDEd by src/shell.c.in, which calls " + strings.Join(used, ", ") + "; not removable (" + reason + ")"})
					reason = ""
				} else {
					reason += "; its INCLUDE in src/shell.c.in is unlinked"
				}
			}
			if reason != "" {
				if err := remove(f, reason); err != nil {
					return err
				}
				continue
			}
		}
		if isCFamily(f) {
			out, lines := blankComments(b, sw.Terms)
			if len(lines) > 0 {
				if err := os.WriteFile(p, out, fi.Mode().Perm()); err != nil {
					return err
				}
				sw.act(SealAction{Path: f, Action: "strip-comments", Reason: "comments mention the function (" + describeHits(bad) + ")", Lines: lines})
			}
		}
	}
	return sw.unlink(ti, removed)
}

func ppBalance(src []byte) int {
	n := 0
	for l := range strings.SplitSeq(stripNonCode(string(src)), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "#") {
			continue
		}
		d := strings.TrimSpace(l[1:])
		switch {
		case strings.HasPrefix(d, "endif"):
			n--
		case strings.HasPrefix(d, "if"):
			n++
		}
	}
	return n
}

const LongComment = 12

func blankComments(src []byte, terms []LeakTerm) ([]byte, []int) {
	var out bytes.Buffer
	var lines []int
	for i := 0; i < len(src); {
		j := skipNonCode(src, i)
		if j == i {
			out.WriteByte(src[i])
			i++
			continue
		}
		seg := src[i:j]
		isComment := len(seg) >= 2 && seg[0] == '/' && (seg[1] == '*' || seg[1] == '/')
		if isComment && !strings.HasPrefix(strings.TrimSpace(string(src[lineStart(src, i):i])), "case OP_") {
			hit := false
			for k := range terms {
				if terms[k].regexp().Match(seg) {
					hit = true
					break
				}
			}
			if hit && bytes.Count(seg, []byte("\n")) >= LongComment {
				ls := bytes.Split(seg, []byte("\n"))
				changed := false
				for k, l := range ls {
					for ti := range terms {
						if terms[ti].regexp().Match(l) {
							switch {
							case k == 0:
								ls[k] = []byte("/*")
							case k == len(ls)-1:
								ls[k] = []byte("*/")
							default:
								ls[k] = []byte("**")
							}
							changed = true
							break
						}
					}
				}
				if changed {
					lines = append(lines, csrc.LineOf(src, i))
				}
				out.Write(bytes.Join(ls, []byte("\n")))
				i = j
				continue
			}
			if hit {
				lines = append(lines, csrc.LineOf(src, i))
				if seg[1] == '/' {
					out.WriteString("//")
				} else {
					out.WriteString("/*")
					out.Write(bytes.Repeat([]byte("\n"), bytes.Count(seg, []byte("\n"))))
					out.WriteString("*/")
				}
				i = j
				continue
			}
		}
		out.Write(seg)
		i = j
	}
	return out.Bytes(), lines
}

var initFuncRe = regexp.MustCompile(`(?m)^int\s+(?:SQLITE_API\s+|__declspec\(dllexport\)\s+)*(sqlite3_\w+_init)\s*\(`)

func (sw *SealedWorkspace) unlink(ti *treeInfo, removed []string) error {
	if len(removed) == 0 {
		return nil
	}
	root := sw.Dir
	type lineRule struct {
		re     *regexp.Regexp
		reason string
	}
	var shellRules []lineRule
	var mkRules []lineRule
	for _, f := range removed {
		base := path.Base(f)
		if inc, ok := ti.includes[f]; ok {
			shellRules = append(shellRules, lineRule{regexp.MustCompile(`^INCLUDE[ \t]+` + regexp.QuoteMeta(inc) + `[ \t]*$`), "INCLUDE of removed " + f})
			stem := strings.TrimSuffix(base, path.Ext(base))
			for _, fn := range sw.initFuncsOf(f, stem) {
				shellRules = append(shellRules, lineRule{regexp.MustCompile(`^[ \t]*` + regexp.QuoteMeta(fn) + `\s*\([^;]*\);[ \t]*$`), "init call of removed " + f})
			}
		}
		if path.Ext(f) == ".c" || path.Ext(f) == ".h" {
			slash := regexp.QuoteMeta(f)
			back := regexp.QuoteMeta(strings.ReplaceAll(f, "/", `\`))
			mkRules = append(mkRules, lineRule{
				regexp.MustCompile(`^[ \t]*(?:[A-Za-z_][A-Za-z0-9_.]*[ \t]*\+?=[ \t]*(?:\$\([A-Za-z_][A-Za-z0-9_.]*\)[ \t]+)?)?\$\(TOP\)[/\\](?:` + slash + `|` + back + `)[ \t]*\\?[ \t]*$`),
				"makefile entry for removed " + f,
			})
		}
	}
	if len(shellRules) > 0 {
		if err := sw.deleteLines("src/shell.c.in", func(l string) (bool, string) {
			for _, r := range shellRules {
				if r.re.MatchString(l) {
					return true, r.reason
				}
			}
			return false, ""
		}); err != nil {
			return err
		}
	}
	if len(mkRules) > 0 {
		for _, mk := range []string{"main.mk", "Makefile.in", "Makefile.msc"} {
			if _, err := os.Stat(filepath.Join(root, mk)); err != nil {
				continue
			}
			if err := sw.deleteLines(mk, func(l string) (bool, string) {
				for _, r := range mkRules {
					if r.re.MatchString(l) {
						return true, r.reason
					}
				}
				return false, ""
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (sw *SealedWorkspace) initFuncsOf(f, stem string) []string {
	if b, ok := sw.removedContent[f]; ok {
		var out []string
		for _, m := range initFuncRe.FindAllSubmatch(b, -1) {
			out = append(out, string(m[1]))
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{"sqlite3_" + stem + "_init"}
}

var mkAssignRe = regexp.MustCompile(`^[ \t]*[A-Za-z_][A-Za-z0-9_.]*[ \t]*\+?=`)

func (sw *SealedWorkspace) deleteLines(file string, del func(string) (bool, string)) error {
	p := filepath.Join(sw.Dir, file)
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
	var out []string
	var gone []int
	reasons := map[string]bool{}
	for i, l := range lines {
		body := strings.TrimRight(l, "\r\n")
		if ok, why := del(body); ok {
			gone = append(gone, i+1)
			reasons[why] = true
			endsCont := strings.HasSuffix(strings.TrimRight(body, " \t"), `\`)
			if m := mkAssignRe.FindString(body); m != "" && endsCont {
				out = append(out, m+" \\\n")
				continue
			}
			if !endsCont && len(out) > 0 {
				prev := strings.TrimRight(out[len(out)-1], "\r\n")
				if t := strings.TrimRight(prev, " \t"); strings.HasSuffix(t, `\`) {
					out[len(out)-1] = strings.TrimRight(strings.TrimSuffix(t, `\`), " \t") + "\n"
				}
			}
			continue
		}
		out = append(out, l)
	}
	if len(gone) == 0 {
		return nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(strings.Join(out, "")), fi.Mode().Perm()); err != nil {
		return err
	}
	var rs []string
	for r := range reasons {
		rs = append(rs, r)
	}
	sort.Strings(rs)
	sw.act(SealAction{Path: file, Action: "unlink", Reason: strings.Join(rs, "; "), Lines: gone})
	return nil
}
