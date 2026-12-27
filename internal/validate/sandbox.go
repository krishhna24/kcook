package validate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

const (
	rlimitEnv    = "KCOOK_SANDBOX_RLIMITS"
	rlimitMarker = "kcook-sandbox"
)

type Limits struct {
	CPU          time.Duration
	AddressSpace int64
	FileSize     int64
	NProc        int
}

var DefaultBuildLimits = Limits{CPU: 10 * time.Minute, AddressSpace: 8 << 30, FileSize: 1 << 30, NProc: 8192}

var DefaultSQLLimits = Limits{CPU: 10 * time.Second, AddressSpace: 2 << 30, FileSize: 64 << 20, NProc: 8192}

type SandboxMode string

const (
	SandboxAuto  SandboxMode = ""
	SandboxBwrap SandboxMode = "bwrap"
	SandboxNone  SandboxMode = "none"
)

type Runner struct {
	Mode      SandboxMode
	Limits    Limits
	Timeout   time.Duration
	MaxOutput int
	ReadOnly  []string
	Writable  []string
	TempRoot  string
	Warn      func(msg string)

	bwrap string
}

func NewRunner() *Runner {
	return &Runner{
		Limits:    DefaultBuildLimits,
		Timeout:   10 * time.Minute,
		MaxOutput: 256 << 10,
		bwrap:     probeBwrap(),
		Warn:      func(msg string) { fmt.Fprintln(os.Stderr, "kcook: WARNING: "+msg) },
	}
}

func (r *Runner) Bind(readOnly, writable []string) *Runner {
	c := *r
	c.ReadOnly = append(append([]string(nil), r.ReadOnly...), readOnly...)
	c.Writable = append(append([]string(nil), r.Writable...), writable...)
	return &c
}

func (r *Runner) WithLimits(l Limits) *Runner {
	c := *r
	c.Limits = l
	return &c
}

func (r *Runner) SandboxName() string {
	switch {
	case r.Mode != SandboxNone && r.bwrap != "":
		return "bwrap"
	case rlimitsSupported:
		return "rlimits-only"
	default:
		return "timeout-only"
	}
}

type RunResult struct {
	Name      string
	Argv      []string
	ExitCode  int
	Signal    string
	SignalNum int
	TimedOut  bool
	Duration  time.Duration
	Stdout    string
	Stderr    string
	Truncated bool
	Sandbox   string
	Err       error
}

func (r RunResult) OK() bool {
	return r.Err == nil && !r.TimedOut && r.Signal == "" && r.ExitCode == 0
}

func (r RunResult) Output() string {
	if r.Stdout == "" {
		return r.Stderr
	}
	if r.Stderr == "" {
		return r.Stdout
	}
	return r.Stderr + "\n" + r.Stdout
}

var warnOnce sync.Once

func (r *Runner) Run(ctx context.Context, cmd engine.Command) RunResult {
	res := RunResult{Name: cmd.Name, Argv: cmd.Argv, ExitCode: -1, Sandbox: r.SandboxName()}
	if len(cmd.Argv) == 0 {
		res.Err = errors.New("empty command")
		return res
	}
	if r.Mode == SandboxBwrap && r.bwrap == "" {
		res.Err = errors.New("bubblewrap required (SandboxBwrap) but not available")
		return res
	}
	if res.Sandbox != "bwrap" && r.Mode != SandboxNone && r.Warn != nil {
		warnOnce.Do(func() {
			r.Warn("bubblewrap is not available: running generated code with only rlimits and a timeout " +
				"(no filesystem or network isolation). Install bubblewrap to sandbox builds.")
		})
	}

	tmp, err := os.MkdirTemp(r.TempRoot, "kcook-run-")
	if err != nil {
		res.Err = fmt.Errorf("per-run temp dir: %w", err)
		return res
	}
	defer removeTemp(tmp)

	timeout := cmd.Timeout
	if timeout == 0 {
		timeout = r.Timeout
	}
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	argv := cmd.Argv
	if res.Sandbox == "bwrap" {
		argv = append(r.bwrapArgs(cmd, tmp), argv...)
	}
	env := cleanEnv(tmp, cmd.Env)
	path, args := argv[0], argv[1:]
	if rlimitsSupported {
		self, err := os.Executable()
		if err != nil {
			res.Err = fmt.Errorf("rlimit helper: %w", err)
			return res
		}
		path, args = self, argv
		env = append(env, rlimitEnv+"="+r.Limits.spec())
	}

	c := exec.CommandContext(runCtx, path, args...)
	c.Dir = cmd.Dir
	c.Env = env
	c.Stdin = strings.NewReader(cmd.Stdin)
	stdout, stderr := newCapture(r.MaxOutput), newCapture(r.MaxOutput)
	c.Stdout, c.Stderr = stdout, stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second

	start := time.Now()
	err = c.Run()
	res.Duration = time.Since(start)
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	res.Truncated = stdout.Truncated() || stderr.Truncated()
	res.TimedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)

	if c.ProcessState == nil {
		res.Err = err
		return res
	}
	ws, _ := c.ProcessState.Sys().(syscall.WaitStatus)
	switch {
	case ws.Signaled():
		res.SignalNum, res.Signal = int(ws.Signal()), ws.Signal().String()
	default:
		res.ExitCode = ws.ExitStatus()
		if res.Sandbox == "bwrap" && res.ExitCode > 128 && res.ExitCode < 128+65 {
			sig := syscall.Signal(res.ExitCode - 128)
			res.SignalNum, res.Signal, res.ExitCode = int(sig), sig.String(), -1
		}
	}
	if res.TimedOut {
		res.Signal, res.SignalNum = "", 0
	}
	if s := strings.TrimSpace(res.Stderr); res.ExitCode == 127 && strings.HasPrefix(s, rlimitMarker+":") ||
		res.Sandbox == "bwrap" && res.ExitCode == 1 && strings.HasPrefix(s, "bwrap: ") {
		res.Err = errors.New(firstLine(s))
	}
	return res
}

func (r *Runner) bwrapArgs(cmd engine.Command, tmp string) []string {
	a := []string{r.bwrap, "--die-with-parent", "--new-session", "--unshare-all"}
	for _, d := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/opt"} {
		a = append(a, "--ro-bind-try", d, d)
	}
	for _, d := range toolPrefixes(cmd.Argv[0]) {
		a = append(a, "--ro-bind-try", d, d)
	}
	a = append(a, "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp")
	for _, p := range r.ReadOnly {
		a = append(a, "--ro-bind-try", p, p)
	}
	for _, p := range r.Writable {
		a = append(a, "--bind-try", p, p)
	}
	a = append(a, "--bind", tmp, tmp)
	if cmd.Dir != "" {
		a = append(a, "--chdir", cmd.Dir)
	}
	return append(a, "--")
}

func toolPrefixes(argv0 string) []string {
	p, err := exec.LookPath(argv0)
	if err != nil {
		return nil
	}
	var out []string
	for _, q := range []string{p, evalSymlinks(p)} {
		prefix := filepath.Dir(filepath.Dir(q))
		if !underSystemDir(prefix) {
			out = append(out, prefix)
		}
	}
	return out
}

func evalSymlinks(p string) string {
	if q, err := filepath.EvalSymlinks(p); err == nil {
		return q
	}
	return p
}

func underSystemDir(p string) bool {
	for _, d := range []string{"/usr", "/bin", "/sbin", "/lib", "/etc", "/opt"} {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return p == "/"
}

func cleanEnv(tmp string, extra []string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{"PATH=" + path, "HOME=" + tmp, "TMPDIR=" + tmp, "LC_ALL=C", "LANG=C", "TERM=dumb"}
	return append(env, extra...)
}

var (
	bwrapOnce sync.Once
	bwrapPath string
)

func probeBwrap() string {
	bwrapOnce.Do(func() {
		p, err := exec.LookPath("bwrap")
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		probe := exec.CommandContext(ctx, p, "--ro-bind", "/", "/", "--dev", "/dev", "--unshare-all", "--die-with-parent", "true")
		if probe.Run() == nil {
			bwrapPath = p
		}
	})
	return bwrapPath
}

func (l Limits) spec() string {
	var parts []string
	add := func(k string, v int64) {
		if v > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", k, v))
		}
	}
	add("cpu", int64((l.CPU+time.Second-1)/time.Second))
	add("as", l.AddressSpace)
	add("fsize", l.FileSize)
	add("nproc", int64(l.NProc))
	parts = append(parts, "core=0")
	return strings.Join(parts, ",")
}

type capture struct {
	max        int
	head, tail []byte
	total      int64
}

func newCapture(max int) *capture {
	if max <= 0 {
		max = 256 << 10
	}
	return &capture{max: max}
}

func (c *capture) Write(p []byte) (int, error) {
	n := len(p)
	c.total += int64(n)
	half := c.max / 2
	if room := half - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head = append(c.head, p[:k]...)
		p = p[k:]
	}
	if len(p) > 0 {
		c.tail = append(c.tail, p...)
		if len(c.tail) > 2*half {
			c.tail = append([]byte(nil), c.tail[len(c.tail)-half:]...)
		}
	}
	return n, nil
}

func (c *capture) tailBytes() []byte {
	if half := c.max / 2; len(c.tail) > half {
		return c.tail[len(c.tail)-half:]
	}
	return c.tail
}

func (c *capture) Truncated() bool {
	return c.total > int64(len(c.head)+len(c.tailBytes()))
}

func (c *capture) String() string {
	t := c.tailBytes()
	if !c.Truncated() {
		return string(c.head) + string(t)
	}
	dropped := c.total - int64(len(c.head)+len(t))
	var b bytes.Buffer
	b.Write(c.head)
	fmt.Fprintf(&b, "\n[... %d bytes elided by kcook ...]\n", dropped)
	b.Write(t)
	return b.String()
}

func removeTemp(dir string) { _ = os.RemoveAll(dir) }

func firstLine(s string) string {
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return before
	}
	return s
}
