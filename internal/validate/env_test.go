package validate

import (
	"context"
	"testing"
)

func TestCheckEnvReportsEverything(t *testing.T) {
	rep := CheckEnv(context.Background())
	for _, name := range []string{"cc", "make", "patch", "git", "bwrap", "tclsh", "tcl.h"} {
		tool := rep.Tool(name)
		if tool.Name != name || tool.Purpose == "" {
			t.Errorf("%s: missing from report: %+v", name, tool)
		}
		if !tool.Found && tool.Hint == "" {
			t.Errorf("%s: missing tools need a hint", name)
		}
		t.Logf("%-6s found=%-5v %s %s", name, tool.Found, tool.Path, tool.Version)
	}
	t.Logf("sandbox: %s", rep.Sandbox)
	if ok, why := rep.TestfixtureReady(); !ok && why == "" {
		t.Error("TestfixtureReady=false needs a reason")
	}
}

func TestCanRunExplainsMissingTools(t *testing.T) {
	rep := EnvReport{Tools: []Tool{{Name: "cc", Found: true}, {Name: "make", Hint: "install GNU make"}}}
	if ok, _ := rep.CanRun(StageSyntax); !ok {
		t.Error("syntax needs only cc")
	}
	if ok, why := rep.CanRun(StageBuild); ok || why != "make not found: install GNU make" {
		t.Errorf("build: ok=%v why=%q", ok, why)
	}
}
