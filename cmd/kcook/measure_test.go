package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/reforacle"
)

func runMeasure(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := rootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"measure"}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func TestMeasureHelp(t *testing.T) {
	out, err := runMeasure(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"clang", "recall", "oracle", "mutation", "--update", "--out"} {
		if !strings.Contains(out, want) {
			t.Errorf("measure help lacks %q:\n%s", want, out)
		}
	}
	out, err = runMeasure(t, "mutation")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"remeasure", "corpus", "power", "~40 min", "~6 min", "~10 min"} {
		if !strings.Contains(out, want) {
			t.Errorf("measure mutation help lacks %q:\n%s", want, out)
		}
	}
}

func TestMeasureSubcommandsHaveHelp(t *testing.T) {
	c, _, err := rootCmd().Find([]string{"measure"})
	if err != nil {
		t.Fatal(err)
	}
	var walk func(*cobra.Command)
	n := 0
	walk = func(c *cobra.Command) {
		n++
		if c.Short == "" || c.Long == "" || !strings.Contains(c.Example, c.CommandPath()) {
			t.Errorf("%s: Short %q, Long %d bytes, Example %q", c.CommandPath(), c.Short, len(c.Long), c.Example)
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(c)
	if n != 8 {
		t.Errorf("%d measure commands, want 8", n)
	}
}

func TestMeasureFlags(t *testing.T) {
	c, _, err := rootCmd().Find([]string{"measure", "mutation", "power"})
	if err != nil {
		t.Fatal(err)
	}
	for name, def := range map[string]string{
		"src": "workspace/sqlite", "suite": "testdata/bench/masked.json", "out": "", "update": "false",
		"clang-cache": ".kcook/clangref", "work": "", "keep-work": "false", "workers": "0", "budget": "0s", "ids": "[]",
	} {
		f := c.Flags().Lookup(name)
		if f == nil {
			f = c.InheritedFlags().Lookup(name)
		}
		if f == nil {
			t.Errorf("--%s missing", name)
		} else if f.DefValue != def {
			t.Errorf("--%s default %q, want %q", name, f.DefValue, def)
		}
	}
}

func TestMeasureOutDir(t *testing.T) {
	for _, c := range []struct {
		o        measureOptions
		name, td string
		want     string
		err      string
	}{
		{measureOptions{}, "oracle", "testdata/reforacle", filepath.Join(".kcook", "measure", "oracle"), ""},
		{measureOptions{Out: "x"}, "oracle", "testdata/reforacle", "x", ""},
		{measureOptions{Update: true}, "oracle", "testdata/reforacle", "testdata/reforacle", ""},
		{measureOptions{Update: true, Out: "x"}, "oracle", "testdata/reforacle", "", "do not pass --out"},
		{measureOptions{Update: true}, "clang", "", "", "no checked-in result"},
		{measureOptions{Out: "testdata/reforacle/"}, "oracle", "testdata/reforacle", "", "pass --update"},
	} {
		got, err := c.o.outDir(c.name, c.td)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%+v: error %v, want %q", c.o, err, c.err)
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("%+v: %q, %v, want %q", c.o, got, err, c.want)
		}
	}
}

func TestMeasureRejectsBadInput(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-sqlite")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"clang", "--src", missing, "--out", t.TempDir()}, "git clone --depth 1"},
		{[]string{"recall", "--src", missing, "--out", t.TempDir()}, "is not a directory"},
		{[]string{"mutation", "remeasure", "--src", missing, "--out", t.TempDir()}, "is not a directory"},
		{[]string{"clang", "--update"}, "no checked-in result"},
		{[]string{"oracle", "--update", "--out", t.TempDir()}, "do not pass --out"},
		{[]string{"mutation", "power", "--workers", "x"}, "invalid argument"},
		{[]string{"oracle", "extra"}, "unknown command"},
	} {
		if _, err := runMeasure(t, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: error %v, want %q", c.args, err, c.want)
		}
	}
}

func TestMeasureOracleMatchesCheckedIn(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every bench case on two engines (about 20 s)")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reforacle.LocalOracle(root); err != nil {
		t.Skip(err)
	}
	t.Chdir(root)
	out := t.TempDir()
	stdout, err := runMeasure(t, "oracle", "--out", out)
	if err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "cases comparable") {
		t.Errorf("no summary:\n%s", stdout)
	}
	for _, name := range []string{"measurement.json", "measurement.md"} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(root, "testdata", "reforacle", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the checked-in file", name)
		}
	}
}
