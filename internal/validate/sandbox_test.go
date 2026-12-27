package validate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

func sh(script string) engine.Command {
	return engine.Command{Name: "sh", Argv: []string{"sh", "-c", script}}
}

func runners(t *testing.T) map[string]*Runner {
	t.Helper()
	out := map[string]*Runner{}
	plain := NewRunner()
	plain.Mode = SandboxNone
	out["rlimits-only"] = plain
	if b := NewRunner(); b.SandboxName() == "bwrap" {
		out["bwrap"] = b
	} else {
		t.Log("bwrap unavailable: only testing the fallback")
	}
	return out
}

func TestRunBasics(t *testing.T) {
	for name, r := range runners(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			res := r.Run(ctx, engine.Command{Argv: []string{"sh", "-c", "read x; echo out:$x; echo err >&2; exit 3"}, Stdin: "hi\n"})
			if res.Err != nil || res.ExitCode != 3 || res.Stdout != "out:hi\n" || res.Stderr != "err\n" {
				t.Fatalf("got %+v", res)
			}
			if res.Sandbox != name {
				t.Errorf("Sandbox = %q, want %q", res.Sandbox, name)
			}
			t.Setenv("KCOOK_SECRET_FOR_TEST", "leak")
			res = r.Run(ctx, sh(`echo "[$KCOOK_SECRET_FOR_TEST]"; echo "$LC_ALL"; test -w "$TMPDIR" && echo tmp-ok`))
			if res.Stdout != "[]\nC\ntmp-ok\n" {
				t.Errorf("env: %q", res.Stdout)
			}
			res = r.Run(ctx, engine.Command{Argv: []string{"kcook-no-such-program"}})
			if res.Err == nil {
				t.Errorf("missing program: want Err, got %+v", res)
			}
		})
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	for name, r := range runners(t) {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			res := r.Run(context.Background(), engine.Command{Argv: []string{"sh", "-c", "sleep 60 & sleep 60"}, Timeout: 300 * time.Millisecond})
			if !res.TimedOut || res.OK() {
				t.Fatalf("want timeout, got %+v", res)
			}
			if res.Signal != "" {
				t.Errorf("our own kill must not look like a crash: %q", res.Signal)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

func TestRunSignalIsReported(t *testing.T) {
	for name, r := range runners(t) {
		t.Run(name, func(t *testing.T) {
			res := r.Run(context.Background(), sh("kill -SEGV $$"))
			if res.Signal != "segmentation fault" || res.ExitCode != -1 {
				t.Fatalf("got signal=%q exit=%d", res.Signal, res.ExitCode)
			}
		})
	}
}

func TestRunRlimits(t *testing.T) {
	if !rlimitsSupported {
		t.Skip("rlimits are Linux-only")
	}
	for name, r := range runners(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			lim := r.WithLimits(Limits{CPU: time.Second, FileSize: 1 << 20, AddressSpace: 1 << 30, NProc: 100000})

			res := lim.Run(ctx, sh("ulimit -t; ulimit -f; ulimit -v"))
			if res.Stdout != "1\n2048\n1048576\n" {
				t.Errorf("limits inside the command: %q (stderr %q)", res.Stdout, res.Stderr)
			}

			res = lim.Run(ctx, sh("while :; do :; done"))
			if res.Signal != "CPU time limit exceeded" {
				t.Errorf("busy loop: want SIGXCPU, got %+v", res)
			}

			dir := t.TempDir()
			res = lim.Bind(nil, []string{dir}).Run(ctx, engine.Command{
				Argv: []string{"sh", "-c", "head -c 2000000 /dev/zero > big"}, Dir: dir,
			})
			if res.OK() {
				t.Errorf("writing 2 MB with a 1 MB file-size limit should fail, got %+v", res)
			}
		})
	}
}

func TestBwrapIsolation(t *testing.T) {
	r := NewRunner()
	if r.SandboxName() != "bwrap" {
		t.Skip("bubblewrap not available")
	}
	ctx := context.Background()
	ro, rw := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(ro, "src.c"), []byte("int x;"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := r.Bind([]string{ro}, []string{rw})

	res := b.Run(ctx, engine.Command{Argv: []string{"sh", "-c", "cat src.c; echo hacked > src.c"}, Dir: ro})
	if res.OK() || !strings.Contains(res.Stdout, "int x;") {
		t.Errorf("read-only source: want readable but not writable, got %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(ro, "src.c")); string(b) != "int x;" {
		t.Fatalf("source was modified: %q", b)
	}
	if res := b.Run(ctx, engine.Command{Argv: []string{"sh", "-c", "echo ok > out"}, Dir: rw}); !res.OK() {
		t.Errorf("writable dir: %+v", res)
	}

	res = b.Run(ctx, sh("cat /proc/net/dev"))
	for _, line := range strings.Split(res.Stdout, "\n")[2:] {
		if f := strings.Fields(line); len(f) > 0 && f[0] != "lo:" {
			t.Errorf("network interface visible in sandbox: %s", line)
		}
	}

	if home, err := os.UserHomeDir(); err == nil && !strings.HasPrefix(ro, home) && !strings.HasPrefix(rw, home) {
		res = b.Run(ctx, engine.Command{Argv: []string{"ls", home}})
		if res.OK() {
			t.Errorf("home directory %s is visible: %q", home, res.Stdout)
		}
	}
}

func TestCaptureKeepsHeadAndTail(t *testing.T) {
	c := newCapture(100)
	for range 1000 {
		if _, err := c.Write([]byte("0123456789")); err != nil {
			t.Fatal(err)
		}
	}
	s := c.String()
	if !c.Truncated() || !strings.HasPrefix(s, strings.Repeat("0123456789", 5)) ||
		!strings.HasSuffix(s, strings.Repeat("0123456789", 5)) || !strings.Contains(s, "9900 bytes elided") {
		t.Errorf("capture: %q", s)
	}
	small := newCapture(100)
	if _, err := small.Write([]byte("short")); err != nil {
		t.Fatal(err)
	}
	if small.Truncated() || small.String() != "short" {
		t.Errorf("small: %q", small.String())
	}
}

func TestRunOutputIsBounded(t *testing.T) {
	r := NewRunner()
	r.Mode, r.MaxOutput = SandboxNone, 4096
	res := r.Run(context.Background(), sh("head -c 1000000 /dev/zero | tr '\\0' x"))
	if !res.OK() || !res.Truncated || len(res.Stdout) > 4096+100 {
		t.Errorf("ok=%v truncated=%v len=%d", res.OK(), res.Truncated, len(res.Stdout))
	}
}

func TestLimitsSpec(t *testing.T) {
	got := Limits{CPU: 1500 * time.Millisecond, AddressSpace: 1024, NProc: 7}.spec()
	if want := "cpu=2,as=1024,nproc=7,core=0"; got != want {
		t.Errorf("spec = %q, want %q", got, want)
	}
}
