package main

import (
	"bytes"
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEverySubcommandHasHelp(t *testing.T) {
	root := rootCmd()
	seen := 0
	for _, c := range root.Commands() {
		if c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		seen++
		if c.Short == "" || c.Long == "" || !strings.Contains(c.Example, "kcook "+c.Name()) {
			t.Errorf("%s: Short %q, Long %d bytes, Example %q", c.Name(), c.Short, len(c.Long), c.Example)
		}
	}
	if seen < 8 {
		t.Errorf("only %d subcommands", seen)
	}
}

func TestCommonFlagsConsistent(t *testing.T) {
	root := rootCmd()
	common := []string{"provider", "model", "budget-usd", "replay", "record", "script", "price-table-date"}
	char := []string{"ranker", "hops", "context-tokens", "max-fan-in", "related", "diverse"}
	type flagInfo struct{ def, usage string }
	ref := map[string]flagInfo{}
	check := func(cmd string, names []string) {
		c, _, err := root.Find([]string{cmd})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			f := c.Flags().Lookup(n)
			if f == nil {
				t.Errorf("%s: no --%s", cmd, n)
				continue
			}
			key := n
			if n == "model" {
				continue
			}
			if r, ok := ref[key]; ok && (r.def != f.DefValue || r.usage != f.Usage) {
				t.Errorf("%s --%s: default %q usage %q, elsewhere %q %q", cmd, n, f.DefValue, f.Usage, r.def, r.usage)
			}
			ref[key] = flagInfo{f.DefValue, f.Usage}
		}
	}
	for _, cmd := range []string{"plan", "run", "bench"} {
		check(cmd, common)
	}
	for _, cmd := range []string{"characterize", "plan", "run"} {
		check(cmd, char)
	}
	if ref["provider"].def != "fake" {
		t.Error("the default provider must be fake (never sends anything)")
	}
	if f := root.PersistentFlags().Lookup("db"); f == nil || f.DefValue != ".kcook/kcook.db" {
		t.Error("--db must be a persistent flag of the root")
	}
}

func TestVersion(t *testing.T) {
	root := rootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"version"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kcook dev", runtime.Version(), "SQLite " + sqliteTarget} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("version output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestDoctorReportsFixes(t *testing.T) {
	dir := t.TempDir()
	o := doctorOptions{DB: filepath.Join(dir, "kcook.db"), Src: filepath.Join(dir, "sqlite"), History: filepath.Join(dir, "hist"), Root: dir}
	var out bytes.Buffer
	missing, err := printDoctor(&out, runDoctor(context.Background(), o))
	if err != nil {
		t.Fatal(err)
	}
	if missing < 2 {
		t.Errorf("missing = %d, want at least the checkout and the index", missing)
	}
	for _, want := range []string{"git clone --depth 1 --branch version-" + sqliteTarget, "run `kcook index", "duckdb", "MISS"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestMissingIndexIsActionable(t *testing.T) {
	db := filepath.Join(t.TempDir(), "none.db")
	for _, args := range [][]string{
		{"inspect", "instr"},
		{"characterize", "--task", filepath.Join(repoRoot, "testdata", "tasks", "instr.yaml")},
		{"plan", "--task", filepath.Join(repoRoot, "testdata", "tasks", "instr.yaml")},
	} {
		root := rootCmd()
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(append(args, "--db", db))
		err := root.ExecuteContext(context.Background())
		if err == nil || !strings.Contains(err.Error(), "run `kcook index workspace/sqlite` first") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
