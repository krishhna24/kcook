package validate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Tool struct {
	Name    string
	Purpose string
	Found   bool
	Path    string
	Version string
	Hint    string
}

type EnvReport struct {
	Tools   []Tool
	Sandbox string
}

func (e EnvReport) Tool(name string) Tool {
	for _, t := range e.Tools {
		if t.Name == name {
			return t
		}
	}
	return Tool{Name: name}
}

func (e EnvReport) Missing() []Tool {
	var out []Tool
	for _, t := range e.Tools {
		if !t.Found {
			out = append(out, t)
		}
	}
	return out
}

func (e EnvReport) CanRun(s Stage) (bool, string) {
	var need []string
	switch s {
	case StageSyntax:
		need = []string{"cc"}
	case StageBuild:
		need = []string{"cc", "make"}
	case StageTestfixture:
		need = []string{"cc", "make", "tclsh", "tcl.h"}
	}
	for _, n := range need {
		if t := e.Tool(n); !t.Found {
			return false, n + " not found: " + t.Hint
		}
	}
	return true, ""
}

func (e EnvReport) TestfixtureReady() (bool, string) {
	for _, n := range []string{"tclsh", "tcl.h"} {
		if t := e.Tool(n); !t.Found {
			return false, n + " not found: " + t.Hint
		}
	}
	return true, ""
}

func CheckEnv(ctx context.Context) EnvReport {
	tclHint := "install Tcl with headers (Debian/Ubuntu: apt install tcl-dev; Homebrew: brew install tcl-tk); " +
		"kcook does not install packages"
	rep := EnvReport{Tools: []Tool{
		program(ctx, "cc", "L1 syntax check and L2 build", "install gcc or clang", []string{"cc"}),
		program(ctx, "make", "L2 build", "install GNU make", []string{"make", "gmake"}),
		program(ctx, "patch", "applying candidate diffs to an overlay", "install GNU patch", []string{"patch"}),
		program(ctx, "git", "worktrees (M4) and diffs", "install git", []string{"git"}),
		program(ctx, "bwrap", "sandboxing builds and SQL runs (ADR-0005)",
			"install bubblewrap and make sure unprivileged user namespaces are enabled", []string{"bwrap"}),
		program(ctx, "tclsh", "building and running SQLite's testfixture (.test files)", tclHint,
			[]string{"tclsh", "tclsh9.0", "tclsh8.6", "tclsh8.7"}),
		tclHeader(tclHint),
	}}
	rep.Sandbox = NewRunner().SandboxName()
	for i, t := range rep.Tools {
		if t.Name == "bwrap" && t.Found && rep.Sandbox != "bwrap" {
			rep.Tools[i].Found = false
			rep.Tools[i].Hint = "bwrap is installed but cannot create a sandbox here (user namespaces disabled?)"
		}
	}
	return rep
}

func program(ctx context.Context, name, purpose, hint string, names []string) Tool {
	t := Tool{Name: name, Purpose: purpose, Hint: hint}
	for _, n := range names {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		t.Found, t.Path = true, p
		t.Version = version(ctx, p)
		break
	}
	return t
}

func version(ctx context.Context, p string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, "--version")
	if strings.HasPrefix(filepath.Base(p), "tclsh") {
		cmd = exec.CommandContext(ctx, p)
		cmd.Stdin = strings.NewReader("puts [info patchlevel]\n")
	}
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	return strings.TrimSpace(firstLine(string(out)))
}

var tclHeaderDirs = []string{
	"/usr/include", "/usr/local/include",
	"/usr/include/tcl", "/usr/include/tcl9.0", "/usr/include/tcl8.6", "/usr/include/tcl8.7",
	"/usr/local/include/tcl8.6", "/opt/homebrew/include", "/home/linuxbrew/.linuxbrew/include",
}

func tclHeader(hint string) Tool {
	t := Tool{Name: "tcl.h", Purpose: "compiling SQLite's testfixture", Hint: hint}
	for _, d := range tclHeaderDirs {
		p := filepath.Join(d, "tcl.h")
		if _, err := os.Stat(p); err == nil {
			t.Found, t.Path = true, p
			break
		}
	}
	return t
}
