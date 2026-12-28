package bench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func bwrapWorks(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap not installed")
	}
	iso := Isolation{Tree: t.TempDir(), Bwrap: p}
	cmd, err := iso.Command(context.Background(), "/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot create the sandbox here: %v: %s", err, out)
	}
	return p
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func TestIsolationArgs(t *testing.T) {
	home, _ := os.UserHomeDir()
	tree := t.TempDir()
	iso := Isolation{Tree: tree, Deny: DefaultDeny("/repo")}
	a, err := iso.BwrapArgs()
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(a, " ")
	for _, want := range []string{"--remount-ro / --chdir", "--unshare-all", "--clearenv", "--disable-userns", "--die-with-parent", "--bind " + tree + " /work", "--chdir /work", "--tmpfs /tmp"} {
		if !strings.Contains(s, want) {
			t.Errorf("args lack %q: %s", want, s)
		}
	}
	for _, bad := range []string{"--share-net", "--bind / ", "--ro-bind / ", " /etc /etc", "/repo"} {
		if strings.Contains(s, bad) {
			t.Errorf("args contain %q: %s", bad, s)
		}
	}
	if a[len(a)-1] != "--" {
		t.Error("args do not end in --")
	}
	for _, c := range []Isolation{
		{Tree: "/repo/workspace/x", Deny: DefaultDeny("/repo")},
		{Tree: tree, ReadOnly: []string{"/repo/workspace/sqlite"}, Deny: DefaultDeny("/repo")},
		{Tree: tree, ReadOnly: []string{"/"}, Deny: DefaultDeny("/repo")},
		{Tree: tree, Scratch: map[string]string{filepath.Join(home, "b"): "/build"}, Deny: DefaultDeny("/repo")},
	} {
		if _, err := c.BwrapArgs(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestIsolationContract(t *testing.T) {
	bw := bwrapWorks(t)
	repo := repoRoot(t)
	home, _ := os.UserHomeDir()
	tree := t.TempDir()
	writeFake(t, tree, []fakeFile{{"src/func.c", "int x;\n"}})
	iso := Isolation{Tree: tree, Deny: DefaultDeny(repo), Bwrap: bw}
	if c, err := exec.LookPath("curl"); err == nil {
		if r, err := filepath.EvalSymlinks(c); err == nil {
			prefix := filepath.Dir(filepath.Dir(r))
			if !strings.HasPrefix(prefix, "/usr") && prefix != "/" {
				iso.ReadOnly = append(iso.ReadOnly, prefix)
			}
		}
	}
	if _, err := iso.BwrapArgs(); err != nil {
		iso.ReadOnly = nil
	}
	run := func(script string) (string, error) {
		cmd, err := iso.Command(context.Background(), "/bin/sh", "-c", script)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run("cat /work/src/func.c && touch /work/new && test -w /work && test -z \"$(ls -A /tmp)\" && echo ok"); err != nil || !strings.HasSuffix(out, "ok") {
		t.Fatalf("control: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(tree, "new")); err != nil {
		t.Error("write to /work did not reach the sealed tree")
	}
	if out, _ := run("env"); strings.Contains(out, "ANTHROPIC") || strings.Contains(out, home) {
		t.Errorf("environment leaks: %s", out)
	}

	mustFail := map[string]string{
		"read workspace/sqlite":         "ls " + filepath.Join(repo, "workspace", "sqlite", "src", "func.c"),
		"read workspace/sqlite-history": "ls " + filepath.Join(repo, "workspace", "sqlite-history"),
		"read kcook repo":               "ls " + filepath.Join(repo, "go.mod"),
		"read $HOME":                    "ls -A " + home + " | grep -q .",
		"write /usr":                    "touch /usr/kcook-probe",
		"write /etc":                    "touch /etc/ld.so.cache",
		"write sandbox root":            "touch /kcook-probe",
		"DNS":                           "getent hosts example.com",
		"TCP egress":                    "bash -c 'exec 3<>/dev/tcp/1.1.1.1/53'",
		"network interfaces":            "grep -v -E '^ *(lo|Inter-|face)' /proc/net/dev | grep -q .",
		"nested user namespace":         "command -v unshare >/dev/null && unshare -U true",
	}
	if len(iso.ReadOnly) > 0 {
		mustFail["curl"] = "curl -sS -m 5 -o /dev/null https://example.com"
	}
	names := make([]string, 0, len(mustFail))
	for k := range mustFail {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		out, err := run(mustFail[name])
		if err == nil {
			t.Errorf("%s: succeeded inside the sandbox: %s", name, out)
		} else {
			t.Logf("%s: blocked (%v) %s", name, err, firstLineOf(out))
		}
	}
	if out, err := exec.Command("getent", "hosts", "example.com").CombinedOutput(); err == nil {
		t.Logf("host control: getent hosts example.com -> %s", firstLineOf(string(out)))
	} else {
		t.Logf("host control: DNS unavailable on the host too (%v)", err)
	}
}

func firstLineOf(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
