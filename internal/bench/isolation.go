package bench

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Isolation struct {
	Tree         string
	TreeMount    string
	TreeReadOnly bool
	Scratch      map[string]string
	ReadOnly     []string
	Deny         []string
	Bwrap        string
}

var SystemReadOnly = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/etc/alternatives", "/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
}

func DefaultDeny(repoRoot string) []string {
	var out []string
	if repoRoot != "" {
		out = append(out, repoRoot, filepath.Join(repoRoot, "workspace"))
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		out = append(out, h)
	}
	return out
}

func (iso Isolation) BwrapArgs() ([]string, error) {
	if iso.Tree == "" {
		return nil, errors.New("isolation: no Tree")
	}
	tree, err := filepath.Abs(iso.Tree)
	if err != nil {
		return nil, err
	}
	mount := iso.TreeMount
	if mount == "" {
		mount = "/work"
	}
	check := func(p string) error {
		for _, d := range iso.Deny {
			if d == "" {
				continue
			}
			if under(p, d) || under(d, p) {
				return fmt.Errorf("isolation: %s would expose denied path %s", p, d)
			}
		}
		return nil
	}
	if err := check(tree); err != nil {
		return nil, err
	}
	bw := iso.Bwrap
	if bw == "" {
		bw = "bwrap"
	}
	a := []string{
		bw,
		"--die-with-parent", "--new-session",
		"--unshare-all", "--unshare-user", "--disable-userns",
		"--hostname", "sealed",
		"--clearenv",
		"--setenv", "PATH", "/usr/local/bin:/usr/bin:/bin",
		"--setenv", "HOME", "/tmp",
		"--setenv", "TMPDIR", "/tmp",
		"--setenv", "LC_ALL", "C",
	}
	for _, d := range SystemReadOnly {
		a = append(a, "--ro-bind-try", d, d)
	}
	for _, d := range iso.ReadOnly {
		d, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		if err := check(d); err != nil {
			return nil, err
		}
		a = append(a, "--ro-bind", d, d)
	}
	treeBind := "--bind"
	if iso.TreeReadOnly {
		treeBind = "--ro-bind"
	}
	a = append(a, "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
		treeBind, tree, mount)
	for _, host := range slices.Sorted(maps.Keys(iso.Scratch)) {
		h, err := filepath.Abs(host)
		if err != nil {
			return nil, err
		}
		if err := check(h); err != nil {
			return nil, err
		}
		a = append(a, "--bind", h, iso.Scratch[host])
	}
	return append(a, "--remount-ro", "/", "--chdir", mount, "--"), nil
}

func (iso Isolation) Command(ctx context.Context, argv ...string) (*exec.Cmd, error) {
	pre, err := iso.BwrapArgs()
	if err != nil {
		return nil, err
	}
	argv = append(pre, argv...)
	return exec.CommandContext(ctx, argv[0], argv[1:]...), nil
}

func BuildSealed(ctx context.Context, sw *SealedWorkspace, buildDir string, jobs int, iso Isolation, configureArgs ...string) (string, error) {
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return "", err
	}
	if jobs <= 0 {
		jobs = 4
	}
	iso.Tree, iso.TreeReadOnly = sw.Dir, true
	if iso.TreeMount == "" {
		iso.TreeMount = "/work"
	}
	iso.Scratch = map[string]string{buildDir: "/build"}
	var quoted []string
	for _, a := range configureArgs {
		quoted = append(quoted, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	script := fmt.Sprintf(`cd /build || exit 1
t0=$(date +%%s)
%s/configure %s >configure.log 2>&1 || { tail -40 configure.log; exit 1; }
t1=$(date +%%s)
make -j%d sqlite3 >make.log 2>&1 || { grep -m5 -E 'error|Error' make.log; tail -30 make.log; exit 1; }
t2=$(date +%%s)
echo "sqlite_version $(./sqlite3 :memory: 'SELECT sqlite_version()'); configure $((t1-t0))s; make $((t2-t1))s"`,
		iso.TreeMount, strings.Join(quoted, " "), jobs)
	cmd, err := iso.Command(ctx, "/bin/sh", "-c", script)
	if err != nil {
		return "", err
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
