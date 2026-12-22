package sqlite

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

var _ engine.Sanitizer = Adapter{}

const (
	sanitizeCompileTimeout = 15 * time.Minute
	sanitizeLinkTimeout    = 2 * time.Minute
	scriptTimeout          = time.Minute
	sanitizeDir            = "sanitize"
	sanitizeCacheVersion   = "kcook-sanitize-v1"
)

var SanitizeFlags = []string{
	"-g", "-O0", "-fno-omit-frame-pointer",
	"-fsanitize=address,undefined", "-fno-sanitize-recover=undefined",
	"-DSQLITE_DEBUG=1", "-DSQLITE_OMIT_LOOKASIDE=1",
	"-DSQLITE_MAX_LENGTH=128000000", "-DSQLITE_MAX_SQL_LENGTH=128000000", "-DSQLITE_MAX_MEMORY=25000000",
	"-DSQLITE_PRINTF_PRECISION_LIMIT=1048576",
	"-DSQLITE_ENABLE_API_ARMOR=1",
	"-fdiagnostics-color=never",
}

var SanitizeLinkFlags = []string{"-fsanitize=address,undefined"}

var SanitizerEnv = []string{
	"ASAN_OPTIONS=detect_leaks=1:allocator_may_return_null=1:max_allocation_size_mb=2048:" +
		"hard_rss_limit_mb=4096:abort_on_error=0:symbolize=1:print_summary=1",
	"UBSAN_OPTIONS=print_stacktrace=1:halt_on_error=1:print_summary=1",
	"LSAN_OPTIONS=print_suppressions=0",
}

func (Adapter) SanitizerProbe(dir string) []engine.Command {
	bin := filepath.Join(dir, "kcook-sanitizer-probe")
	argv := append([]string{compiler(), "-x", "c"}, SanitizeFlags...)
	argv = append(argv, "-o", bin, "-")
	return []engine.Command{
		{Name: "sanitizer-probe-cc", Argv: argv, Dir: dir, Stdin: "#include <stdlib.h>\nint main(void){ char *p = malloc(8); p[0] = 1; free(p); return 0; }\n", Timeout: time.Minute},
		{Name: "sanitizer-probe-run", Argv: []string{bin}, Dir: dir, Env: SanitizerEnv, Timeout: 30 * time.Second},
	}
}

func SanitizedShell(ws engine.Workspace) string {
	return filepath.Join(ws.Build, sanitizeDir, "sqlite3")
}

func SanitizeCacheDir() string {
	if d := os.Getenv("KCOOK_CACHE_DIR"); d != "" {
		return filepath.Join(d, "sanitize")
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "kcook", "sanitize")
	}
	return ""
}

func (Adapter) SanitizerSteps(ws engine.Workspace) ([]engine.Command, []string, string) {
	if ws.Build == "" || !isSQLiteTree(ws.Src) {
		return nil, nil, "workspace is not a buildable SQLite tree"
	}
	mk := filepath.Join(ws.Build, "Makefile")
	for _, f := range []string{"Makefile", "sqlite3.c", "shell.c", "sqlite3.h"} {
		if !exists(filepath.Join(ws.Build, f)) {
			return nil, nil, "the normal build has not produced " + f + " in " + ws.Build
		}
	}
	out := filepath.Join(ws.Build, sanitizeDir)
	cache := SanitizeCacheDir()
	cc := compiler()

	cflags := append([]string(nil), SanitizeFlags...)
	cflags = append(cflags, featureFlags(mk)...)
	cflags = append(cflags, makeVarFlags(mk, "SHELL_OPT")...)
	cflags = append(cflags, "-D_HAVE_SQLITE_CONFIG_H", "-DBUILD_sqlite", "-I"+ws.Build)
	for _, d := range []string{"src", "ext/rtree", "ext/icu", "ext/fts3", "ext/session", "ext/misc"} {
		cflags = append(cflags, "-I"+filepath.Join(ws.Src, filepath.FromSlash(d)))
	}
	var libs []string
	for _, v := range []string{"LDFLAGS.zlib", "LDFLAGS.math", "LDFLAGS.pthread", "LDFLAGS.dlopen", "LDFLAGS.rt"} {
		libs = append(libs, makeVarFlags(mk, v)...)
	}

	recipe := strings.NewReplacer(ws.Build, "$BUILD", ws.Src, "$SRC").Replace(strings.Join(cflags, "\x00"))
	ccID := compilerIdentity(cc)
	headers := []string{filepath.Join(ws.Build, "sqlite3.h"), filepath.Join(ws.Build, "sqlite_cfg.h")}

	var cmds []engine.Command
	var objs []string
	for _, unit := range []string{"sqlite3.c", "shell.c"} {
		src := filepath.Join(ws.Build, unit)
		obj := filepath.Join(out, strings.TrimSuffix(unit, ".c")+".o")
		key, err := contentKey([]string{sanitizeCacheVersion, ccID, recipe}, append([]string{src}, headers...))
		cached := ""
		if err == nil && cache != "" {
			cached = filepath.Join(cache, strings.TrimSuffix(unit, ".c")+"-"+key[:24]+".o")
		}
		if cached != "" && exists(cached) {
			objs = append(objs, cached)
			continue
		}
		argv := append([]string{cc}, cflags...)
		argv = append(argv, "-c", src, "-o", obj)
		cmds = append(cmds, engine.Command{Name: "sanitize-cc " + unit, Argv: argv, Dir: out, Timeout: sanitizeCompileTimeout})
		if cached != "" {
			cmds = append(cmds, engine.Command{
				Name: "sanitize-cache " + unit,
				Argv: []string{"sh", "-c", `cp "$1" "$2.tmp.$$" 2>/dev/null && mv -f "$2.tmp.$$" "$2" 2>/dev/null; exit 0`, "sh", obj, cached},
				Dir:  out, Timeout: time.Minute,
			})
		}
		objs = append(objs, obj)
	}
	link := append([]string{cc}, SanitizeLinkFlags...)
	link = append(link, "-o", SanitizedShell(ws))
	link = append(link, objs...)
	link = append(link, libs...)
	cmds = append(cmds, engine.Command{Name: "sanitize-link", Argv: link, Dir: out, Timeout: sanitizeLinkTimeout})

	writable := []string{out}
	if cache != "" {
		writable = append(writable, cache)
	}
	return cmds, writable, ""
}

func (Adapter) ScriptCommand(ws engine.Workspace, dir, sql string, sanitized bool) (engine.Command, bool) {
	shell := filepath.Join(ws.Build, "sqlite3")
	argv := []string{"-batch", "-noinit", "-nullvalue", "NULL"}
	var env []string
	if sanitized {
		shell, env = SanitizedShell(ws), SanitizerEnv
		argv = append(argv, "-cmd", ".trace stderr")
	}
	if ws.Build == "" || !exists(shell) {
		return engine.Command{}, false
	}
	return engine.Command{
		Name:    "script",
		Argv:    append(append([]string{shell}, argv...), ":memory:"),
		Dir:     dir,
		Env:     env,
		Stdin:   sql,
		Timeout: scriptTimeout,
	}, true
}

func makeVarFlags(makefile, name string) []string {
	var out []string
	for _, f := range makeVarFields(makefile, name) {
		if !strings.Contains(f, "$(") {
			out = append(out, f)
		}
	}
	return out
}

func compilerIdentity(cc string) string {
	p, err := exec.LookPath(cc)
	if err != nil {
		return cc
	}
	if q, err := filepath.EvalSymlinks(p); err == nil {
		p = q
	}
	fi, err := os.Stat(p)
	if err != nil {
		return p
	}
	return fmt.Sprintf("%s|%d|%d", p, fi.Size(), fi.ModTime().UnixNano())
}

func contentKey(strs, files []string) (string, error) {
	h := sha256.New()
	for _, s := range strs {
		h.Write(append([]byte(s), 0))
	}
	for _, f := range files {
		if fh, err := os.Open(f); err == nil {
			_, err = io.Copy(h, fh)
			_ = fh.Close()
			if err != nil {
				return "", err
			}
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var amalgBannerRE = regexp.MustCompile(`^/\*{14} (Begin file (\S+)|Include \S+ in the middle of (\S+)|Continuing where we left off in (\S+)|End of (\S+)) \*+/\s*$`)

func (Adapter) SourceLocation(ws engine.Workspace, file string, line int) (string, int, bool) {
	if line <= 0 {
		return "", 0, false
	}
	if filepath.Base(file) == "sqlite3.c" && ws.Build != "" {
		f, err := os.Open(filepath.Join(ws.Build, "sqlite3.c"))
		if err != nil {
			return "", 0, false
		}
		tail, ln, ok := MapAmalgamationLine(f, line)
		_ = f.Close()
		if !ok {
			return "", 0, false
		}
		return resolveTail(ws.Src, tail), ln, true
	}
	if ws.Src != "" && filepath.IsAbs(file) {
		if rel, err := filepath.Rel(ws.Src, file); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel), line, true
		}
	}
	return "", 0, false
}

func MapAmalgamationLine(r io.Reader, n int) (tail string, line int, ok bool) {
	type frame struct {
		name string
		ln   int
	}
	var stack []frame
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for i := 1; sc.Scan(); i++ {
		var m []string
		if text := sc.Text(); strings.HasPrefix(text, "/**************") {
			m = amalgBannerRE.FindStringSubmatch(text)
		}
		switch {
		case m != nil && m[2] != "":
			stack = append(stack, frame{name: m[2]})
		case m != nil && m[4] != "":
		case m != nil && m[5] != "":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case len(stack) > 0:
			top := &stack[len(stack)-1]
			top.ln++
			if i == n {
				return top.name, top.ln, true
			}
		}
		if i >= n {
			return "", 0, false
		}
	}
	return "", 0, false
}

func resolveTail(src, tail string) string {
	if src == "" {
		return tail
	}
	if exists(filepath.Join(src, "src", tail)) {
		return "src/" + tail
	}
	for _, pat := range []string{"ext/*/" + tail, "ext/*/*/" + tail} {
		if m, _ := filepath.Glob(filepath.Join(src, filepath.FromSlash(pat))); len(m) > 0 {
			if rel, err := filepath.Rel(src, m[0]); err == nil {
				return filepath.ToSlash(rel)
			}
		}
	}
	return tail
}
