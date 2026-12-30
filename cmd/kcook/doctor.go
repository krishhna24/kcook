package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/llm/anthropic"
	"github.com/krishhna24/kcook/internal/llm/openai"
	"github.com/krishhna24/kcook/internal/reforacle"
	"github.com/krishhna24/kcook/internal/store"
	"github.com/krishhna24/kcook/internal/validate"
)

type check struct {
	Name   string
	OK     bool
	Core   bool
	Detail string
	Fix    string
	For    string
}

type doctorOptions struct {
	DB      string
	Src     string
	History string
	Root    string
}

func doctorCmd(dbPath *string) *cobra.Command {
	o := doctorOptions{Root: "."}
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the environment: compilers, sandbox, Tcl, reference engines, the SQLite tree and the index",
		Long: `Doctor checks everything kcook uses and prints what is ready and, for what
is not, how to fix it. It never installs or changes anything.

Core items (marked *) are what the pipeline from 'kcook index' to
'kcook run --validate-level L3' and 'make demo' need; doctor exits non-zero
when one is missing. The rest enable optional stages and test suites.`,
		Example: `  kcook doctor
  kcook doctor --src /path/to/sqlite --db /tmp/kcook.db`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.DB = *dbPath
			missing, err := printDoctor(cmd.OutOrStdout(), runDoctor(cmd.Context(), o))
			if err != nil {
				return err
			}
			if missing > 0 {
				return fmt.Errorf("%d core item(s) missing (see above)", missing)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&o.Src, "src", "workspace/sqlite", "SQLite "+sqliteTarget+" checkout")
	cmd.Flags().StringVar(&o.History, "history", "workspace/sqlite-history", "full-history SQLite clone (contamination tasks only)")
	return cmd
}

func runDoctor(ctx context.Context, o doctorOptions) []check {
	env := validate.CheckEnv(ctx)
	var out []check
	tool := func(name, forWhat string, core bool) {
		t := env.Tool(name)
		c := check{Name: name, OK: t.Found, Core: core, For: forWhat, Fix: t.Hint}
		if t.Found {
			c.Detail = t.Path
			if t.Version != "" {
				c.Detail += " (" + t.Version + ")"
			}
		} else {
			c.Detail = "not found"
		}
		out = append(out, c)
	}
	tool("cc", "L1 syntax check, L2/L3 builds (tree-sitter also needs it at go build time)", true)
	tool("make", "L2/L3 builds of SQLite", true)
	tool("git", "session worktrees and diffs", true)
	tool("patch", "applying bench patches to overlays", false)
	tool("bwrap", "sandboxing builds and SQL runs of generated code (without it: rlimits and timeouts only)", false)
	tool("tclsh", "SQLite's testfixture (--validate-level full)", false)
	tool("tcl.h", "compiling testfixture (--validate-level full)", false)

	clang := check{
		Name: "clang", For: "clang ground truth (internal/clangref, the gated recall/precision tests)",
		Fix: "install clang, or set KCOOK_CLANG to a clang binary",
	}
	if p := os.Getenv("KCOOK_CLANG"); p != "" {
		clang.OK, clang.Detail = fileExecutable(p), p+" (KCOOK_CLANG)"
	} else if p, err := exec.LookPath("clang"); err == nil {
		clang.OK, clang.Detail = true, p
	} else {
		clang.Detail = "not found"
	}
	out = append(out, clang)

	duck, ok := reforacle.DuckDBBin(o.Root)
	out = append(out, check{
		Name: "duckdb", OK: ok, Detail: found(duck, ok), For: "the DuckDB reference oracle (internal/reforacle tests)",
		Fix: "put the DuckDB CLI at .kcook/tools/duckdb (https://duckdb.org/docs/installation), or set KCOOK_DUCKDB_BIN",
	})

	shell, ok := reforacle.SQLiteBin(o.Root)
	sc := check{
		Name: "sqlite3 " + sqliteTarget + " shell", OK: ok, Detail: found(shell, ok),
		For: "bench expected values and the reference oracle (KCOOK_SQLITE_BIN)",
		Fix: "build it from the checkout: mkdir -p .kcook/bench-oracle && cd .kcook/bench-oracle && ../../workspace/sqlite/configure --dev && make sqlite3; or set KCOOK_SQLITE_BIN",
	}
	if ok {
		if v := shellVersion(ctx, shell); !strings.HasPrefix(v, sqliteTarget) {
			sc.OK, sc.Detail = false, fmt.Sprintf("%s reports %q, want %s", shell, v, sqliteTarget)
		}
	}
	out = append(out, sc)

	src := check{
		Name: "SQLite checkout", Core: true, For: "kcook index, run and bench (KCOOK_SQLITE_SRC for the gated tests)",
		Fix: "git clone --depth 1 --branch version-" + sqliteTarget + " https://github.com/sqlite/sqlite " + o.Src,
	}
	if b, err := os.ReadFile(filepath.Join(o.Src, "VERSION")); err != nil {
		src.Detail = o.Src + " not found"
	} else if v := strings.TrimSpace(string(b)); v != sqliteTarget {
		src.Detail = fmt.Sprintf("%s is SQLite %s, want %s", o.Src, v, sqliteTarget)
	} else if _, err := os.Stat(filepath.Join(o.Src, ".git")); err != nil {
		src.Detail = o.Src + " is SQLite " + v + " but not a git checkout (kcook run snapshots HEAD)"
	} else {
		src.OK, src.Detail = true, o.Src+" (SQLite "+v+", git checkout)"
	}
	out = append(out, src)

	hist := check{
		Name: "SQLite history clone", For: "contamination tasks (bench --sealed; KCOOK_SQLITE_HISTORY)",
		Fix: "git clone https://github.com/sqlite/sqlite " + o.History,
	}
	if _, err := os.Stat(filepath.Join(o.History, ".git")); err == nil {
		hist.OK, hist.Detail = true, o.History
	} else {
		hist.Detail = o.History + " not found"
	}
	out = append(out, hist)

	out = append(out, storeCheck(ctx, o))

	out = append(out, providerKeyChecks(os.Getenv)...)
	return out
}

func providerKeyChecks(getenv func(string) string) []check {
	set := func(v string) bool { return strings.TrimSpace(getenv(v)) != "" }
	var out []check

	key := check{Name: anthropic.EnvAPIKey, OK: true, For: "live calls only (--provider anthropic without --replay); never needed for --replay, --script or make demo"}
	if set(anthropic.EnvAPIKey) {
		key.Detail = "set (not shown); live calls still need --provider anthropic and an explicit --budget-usd"
	} else {
		key.Detail = "not set (fine: no paid calls)"
	}
	out = append(out, key)

	for _, name := range openai.Presets() {
		info, ok := llm.LookupProviderInfo(name)
		if !ok {
			continue
		}
		c := check{
			Name: "provider " + name, OK: true,
			For: fmt.Sprintf("live $0 calls with --provider %s --model ID (%s); never needed for --replay", name, llm.HostOf(info.DefaultBaseURL)),
		}
		var have, missing []string
		vars := append([]string{}, info.ExtraEnv...)
		if info.EnvKey != "" {
			vars = append([]string{info.EnvKey}, vars...)
		}
		for _, v := range vars {
			if set(v) {
				have = append(have, v)
			} else if v != info.EnvKey || !info.KeyOptional {
				missing = append(missing, v)
			}
		}
		switch {
		case info.KeyOptional && len(missing) == 0:
			c.Detail = "no key needed"
			if len(have) > 0 {
				c.Detail += "; " + strings.Join(have, ", ") + " set (not shown)"
			}
			c.Detail += "; start llama-server first (see the local preset in internal/llm/openai)"
		case len(missing) == 0:
			c.Detail = strings.Join(have, ", ") + " set (not shown)"
		default:
			c.Detail = strings.Join(missing, ", ") + " not set (fine unless you use --provider " + name + ")"
			if len(have) > 0 {
				c.Detail += "; " + strings.Join(have, ", ") + " set (not shown)"
			}
		}
		out = append(out, c)
	}
	return out
}

func storeCheck(ctx context.Context, o doctorOptions) check {
	c := check{
		Name: "index (" + o.DB + ")", Core: true, For: "kcook characterize, plan and inspect",
		Fix: "run `kcook index " + o.Src + "`",
	}
	if _, err := os.Stat(o.DB); err != nil {
		c.Detail = "no database yet"
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := store.Open(ctx, o.DB)
	if err != nil {
		c.Detail = "cannot open: " + err.Error()
		return c
	}
	defer func() { _ = s.Close() }()
	l, err := s.LoadIndex(ctx, "")
	if err != nil {
		c.Detail = "no index saved: " + err.Error()
		return c
	}
	c.Detail = fmt.Sprintf("%s index of %s: %d symbols, %d registrations", l.Engine, l.Index.Root, len(l.Index.Symbols), len(l.Registrations))
	if _, err := os.Stat(l.Index.Root); err != nil {
		c.Detail += "; but that tree is gone"
		c.Fix = "re-run `kcook index " + o.Src + "`"
		return c
	}
	c.OK = true
	return c
}

func printDoctor(w io.Writer, checks []check) (missing int, err error) {
	p := &printer{w: w}
	p.printf("kcook %s doctor (target SQLite %s; * = core)\n\n", buildVersion(), sqliteTarget)
	for _, c := range checks {
		mark := "ok  "
		if !c.OK {
			mark = "MISS"
			if c.Core {
				missing++
			}
		}
		core := " "
		if c.Core {
			core = "*"
		}
		p.printf("[%s]%s %-24s %s\n", mark, core, c.Name, c.Detail)
		p.printf("              for: %s\n", c.For)
		if !c.OK && c.Fix != "" {
			p.printf("              fix: %s\n", c.Fix)
		}
	}
	p.printf("\n")
	if missing == 0 {
		p.printf("core pipeline ready: kcook index → characterize → plan → run (L1-L3); make demo works.\n")
	} else {
		p.printf("%d core item(s) missing: fix the lines marked MISS* above.\n", missing)
	}
	return missing, p.err
}

func found(path string, ok bool) string {
	if ok {
		return path
	}
	return path + " not found or not executable"
}

func fileExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

func shellVersion(ctx context.Context, bin string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
