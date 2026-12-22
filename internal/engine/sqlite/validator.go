package sqlite

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

var _ engine.Validator = Adapter{}

const (
	configureTimeout = 2 * time.Minute
	headersTimeout   = 2 * time.Minute
	buildTimeout     = 10 * time.Minute
	syntaxTimeout    = time.Minute
	sqlTimeout       = 10 * time.Second
)

var generatedHeaders = []string{"sqlite3.h", "parse.h", "opcodes.h", "pragma.h", "keywordhash.h"}

var strictFlags = []string{
	"-Werror=implicit-function-declaration",
	"-Werror=incompatible-pointer-types",
	"-Werror=int-conversion",
	"-Werror=implicit-int",
	"-fdiagnostics-color=never",
}

func compiler() string {
	if cc := os.Getenv("KCOOK_CC"); cc != "" {
		return cc
	}
	return "cc"
}

func isSQLiteTree(root string) bool { return exists(filepath.Join(root, "src", "sqlite.h.in")) }

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func configure(ws engine.Workspace) []engine.Command {
	if exists(filepath.Join(ws.Build, "Makefile")) {
		return nil
	}
	return []engine.Command{{
		Name:    "configure",
		Argv:    []string{filepath.Join(ws.Src, "configure"), "--dev"},
		Dir:     ws.Build,
		Timeout: configureTimeout,
	}}
}

func (Adapter) SyntaxPrep(ws engine.Workspace) []engine.Command {
	if ws.Build == "" || !isSQLiteTree(ws.Src) {
		return nil
	}
	var missing []string
	for _, h := range generatedHeaders {
		if !exists(filepath.Join(ws.Build, h)) {
			missing = append(missing, h)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return append(configure(ws), engine.Command{
		Name:    "headers",
		Argv:    append([]string{"make"}, missing...),
		Dir:     ws.Build,
		Timeout: headersTimeout,
	})
}

func (Adapter) SyntaxCheck(ws engine.Workspace, file string) engine.Command {
	abs := filepath.Join(ws.Src, filepath.FromSlash(file))
	argv := []string{compiler(), "-fsyntax-only"}
	argv = append(argv, strictFlags...)
	if ws.Build != "" && isSQLiteTree(ws.Src) {
		argv = append(argv,
			"-I"+ws.Build,
			"-I"+filepath.Join(ws.Src, "src"),
			"-I"+filepath.Join(ws.Src, "ext", "misc"),
			"-D_HAVE_SQLITE_CONFIG_H", "-DSQLITE_CORE")
		argv = append(argv, featureFlags(filepath.Join(ws.Build, "Makefile"))...)
	} else {
		argv = append(argv, "-I"+ws.Src)
	}
	dir := ws.Build
	if dir == "" {
		dir = filepath.Dir(abs)
	}
	return engine.Command{Name: "syntax", Argv: append(argv, abs), Dir: dir, Timeout: syntaxTimeout}
}

func featureFlags(makefile string) []string {
	var flags []string
	for _, f := range makeVarFields(makefile, "OPT_FEATURE_FLAGS") {
		if strings.HasPrefix(f, "-D") {
			flags = append(flags, f)
		}
	}
	return flags
}

func makeVarFields(makefile, name string) []string {
	b, err := os.ReadFile(makefile)
	if err != nil {
		return nil
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(k), "?")) == name {
			return strings.Fields(v)
		}
	}
	return nil
}

func (Adapter) BuildSteps(ws engine.Workspace) []engine.Command {
	if ws.Build == "" || !isSQLiteTree(ws.Src) {
		return nil
	}
	return append(configure(ws), engine.Command{
		Name:    "make",
		Argv:    []string{"make", "-j" + strconv.Itoa(runtime.NumCPU()), "sqlite3"},
		Dir:     ws.Build,
		Timeout: buildTimeout,
	})
}

func (Adapter) SQLCommand(ws engine.Workspace, dir, sql string) (engine.Command, bool) {
	shell := filepath.Join(ws.Build, "sqlite3")
	if ws.Build == "" || !exists(shell) {
		return engine.Command{}, false
	}
	return engine.Command{
		Name:    "sql",
		Argv:    []string{shell, "-batch", "-bail", "-noinit", "-nullvalue", "NULL", ":memory:"},
		Dir:     dir,
		Stdin:   sql,
		Timeout: sqlTimeout,
	}, true
}
