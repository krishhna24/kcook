package bench

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type protection int

const (
	free protection = iota
	unlinkable
	core
)

type treeInfo struct {
	root     string
	files    []string
	prot     map[string]protection
	includes map[string]string
}

var coreTopLevel = map[string]bool{
	"configure": true, "auto.def": true, "main.mk": true, "Makefile.in": true,
	"Makefile.linux-generic": true, "Makefile.linux-gcc": true, "Makefile.msc": true,
	"VERSION": true, "manifest": true, "manifest.uuid": true, "manifest.tags": true,
	"sqlite.pc.in": true, "sqlite3.pc.in": true, "configure.ac": true, "aclocal.m4": true,
	"config.guess": true, "config.sub": true, "install-sh": true, "ltmain.sh": true,
	"sqlite_cfg.h.in": true, "make.bat": true, "mkso.sh": true,
}

var coreBuildScripts = []string{"tool/mksqlite3c.tcl", "tool/mksqlite3h.tcl", "ext/fts5/tool/mkfts5c.tcl"}

var (
	srcTestFileRe = regexp.MustCompile(`^src/test[^/]*\.[ch]$`)
	fileTokenRe   = regexp.MustCompile(`[A-Za-z0-9_+.-]+\.(?:c|h|y)\b`)
	shellIncRe    = regexp.MustCompile(`(?m)^INCLUDE[ \t]+(\S+)[ \t]*$`)
)

func classifyTree(root string) (*treeInfo, error) {
	ti := &treeInfo{root: root, prot: map[string]protection{}, includes: map[string]string{}}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		ti.files = append(ti.files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(ti.files)

	stems := map[string]bool{}
	for _, s := range coreBuildScripts {
		b, err := os.ReadFile(filepath.Join(root, s))
		if err != nil {
			continue
		}
		for _, m := range fileTokenRe.FindAllString(string(b), -1) {
			m = path.Base(m)
			stems[m] = true
			stems[strings.TrimSuffix(m, path.Ext(m))] = true
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "src/shell.c.in")); err == nil {
		for _, m := range shellIncRe.FindAllStringSubmatch(string(b), -1) {
			rel := path.Clean(path.Join("src", m[1]))
			ti.includes[rel] = m[1]
		}
	}
	for _, f := range ti.files {
		ti.prot[f] = classifyFile(f, stems, ti.includes)
	}
	return ti, nil
}

func classifyFile(f string, stems map[string]bool, includes map[string]string) protection {
	top, _, nested := strings.Cut(f, "/")
	switch {
	case !nested:
		if coreTopLevel[f] {
			return core
		}
		return free
	case top == "tool" || top == "autosetup" || top == "autoconf":
		if isDocFile(f) {
			return free
		}
		return core
	case top == "src":
		if srcTestFileRe.MatchString(f) || strings.HasSuffix(f, ".md") {
			return free
		}
		return core
	case top == "ext":
		if _, ok := includes[f]; ok {
			return unlinkable
		}
		parts := strings.Split(f, "/")
		if len(parts) >= 4 && parts[2] == "tool" {
			return core
		}
		base := path.Base(f)
		if stems[base] || stems[strings.TrimSuffix(base, path.Ext(base))] {
			return core
		}
	}
	return free
}

var binaryExt = map[string]bool{
	".o": true, ".obj": true, ".a": true, ".lib": true, ".so": true, ".dylib": true,
	".dll": true, ".exe": true, ".wasm": true, ".jar": true, ".class": true, ".pyc": true,
}

func isDocFile(f string) bool {
	top, _, _ := strings.Cut(f, "/")
	if top == "doc" || top == "www" {
		return true
	}
	switch strings.ToLower(path.Ext(f)) {
	case ".md", ".html", ".htm", ".wiki", ".txt", ".pdf":
		return true
	}
	return strings.HasPrefix(strings.ToUpper(path.Base(f)), "README")
}

func isPrebuilt(f string, head []byte) bool {
	if binaryExt[strings.ToLower(path.Ext(f))] {
		return true
	}
	for _, magic := range [][]byte{
		[]byte("\x7fELF"), []byte("!<arch>\n"), []byte("\x00asm"),
		{0xfe, 0xed, 0xfa, 0xce},
		{0xfe, 0xed, 0xfa, 0xcf},
		{0xce, 0xfa, 0xed, 0xfe},
		{0xcf, 0xfa, 0xed, 0xfe},
		{0xca, 0xfe, 0xba, 0xbe},
	} {
		if bytes.HasPrefix(head, magic) {
			return true
		}
	}
	if len(head) >= 0x40 && head[0] == 'M' && head[1] == 'Z' {
		off := int(head[0x3c]) | int(head[0x3d])<<8 | int(head[0x3e])<<16 | int(head[0x3f])<<24
		if off >= 0 && off+4 <= len(head) && string(head[off:off+4]) == "PE\x00\x00" {
			return true
		}
	}
	return false
}

func isBinary(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8192)], 0) >= 0 }
