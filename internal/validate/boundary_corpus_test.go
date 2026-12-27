package validate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
)

type boundaryCorpus struct {
	Functions []engine.FunctionShape `json:"functions"`
	Patches   []struct {
		File        string `json:"file"`
		Boundary    Status `json:"boundary"`
		Kind        Kind   `json:"kind"`
		FailFile    string `json:"fail_file"`
		Symbol      string `json:"symbol"`
		Consistency Status `json:"consistency"`
	} `json:"patches"`
}

func TestBoundaryCorpusSQLite(t *testing.T) {
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout to run the boundary sweep on the seeded patches")
	}
	env := CheckEnv(context.Background())
	if ok, why := env.CanRun(StageBuild); !ok {
		t.Skip(why)
	}
	if ok, why := probeSanitizer(context.Background(), NewRunner(), sqlite.Adapter{}); !ok {
		t.Skip(why)
	}
	if os.Getenv("KCOOK_CACHE_DIR") == "" {
		if err := os.Setenv("KCOOK_CACHE_DIR", t.TempDir()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Unsetenv("KCOOK_CACHE_DIR"); err != nil {
				t.Error(err)
			}
		})
	}
	raw, err := os.ReadFile(filepath.Join(corpusDir, "boundary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bc boundaryCorpus
	if err := json.Unmarshal(raw, &bc); err != nil {
		t.Fatal(err)
	}
	c := loadCorpus(t)

	for _, e := range bc.Patches {
		t.Run(strings.TrimSuffix(filepath.Base(e.File), ".diff"), func(t *testing.T) {
			t.Parallel()
			diff, err := os.ReadFile(filepath.Join(corpusDir, e.File))
			if err != nil {
				t.Fatal(err)
			}
			tmp := t.TempDir()
			ov, err := NewOverlay(src, filepath.Join(tmp, "tree"))
			if err != nil {
				t.Fatal(err)
			}
			runner := NewRunner()
			changed, err := ov.ApplyPatch(context.Background(), runner, diff)
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			build := filepath.Join(tmp, "build")
			if err := os.Mkdir(build, 0o755); err != nil {
				t.Fatal(err)
			}
			p := &Pipeline{
				Engine: sqlite.Adapter{}, Runner: runner, Env: &env, RunAllL3: true,
				Testfixture: TestfixtureOptions{Disabled: true},
				Boundary:    BoundaryOptions{Enabled: true, Consistency: true},
			}
			in := Input{
				WS: engine.Workspace{Src: ov.Dir, Build: build}, Base: src, Changed: changed,
				Cases: c.Cases, Functions: bc.Functions,
			}
			start := time.Now()
			rep := p.Run(context.Background(), in)
			t.Logf("pipeline %s, sandbox %s", time.Since(start).Round(time.Millisecond), rep.Sandbox)
			logStages(t, rep)

			b := rep.Stage(StageBoundary)
			if b.Status != e.Boundary {
				t.Errorf("boundary stage %s (%s), want %s; failures: %v", b.Status, b.Reason, e.Boundary, b.Failures)
			}
			if e.Kind != "" && len(b.Failures) > 0 {
				f := b.Failures[0]
				if f.Kind != e.Kind {
					t.Errorf("first boundary failure kind %s, want %s: %s", f.Kind, e.Kind, f)
				}
				if e.FailFile != "" && f.File != e.FailFile {
					t.Errorf("failure file %q, want %q", f.File, e.FailFile)
				}
				if e.Symbol != "" && !strings.Contains(f.Message, e.Symbol) {
					t.Errorf("failure %q does not name %s", f.Message, e.Symbol)
				}
				t.Logf("first boundary failure: %s\n%s", f, f.Raw)
			}
			if cs := rep.Stage(StageConsistency); cs.Status != e.Consistency {
				t.Errorf("consistency stage %s (%s), want %s; failures: %v", cs.Status, cs.Reason, e.Consistency, cs.Failures)
			}

			if e.Boundary == StatusPass && e.Consistency == StatusPass && strings.HasPrefix(filepath.Base(e.File), "good") {
				start := time.Now()
				rep2 := p.Run(context.Background(), in)
				b2 := rep2.Stage(StageBoundary)
				t.Logf("second run (cache): pipeline %s, boundary %s %v", time.Since(start).Round(time.Millisecond), b2.Duration.Round(time.Millisecond), b2.Notes)
				for _, r := range b2.Runs {
					if strings.HasPrefix(r.Name, "sanitize-cc") {
						t.Errorf("second run recompiled %s: cache miss", r.Name)
					}
				}
				if b2.Status != StatusPass {
					t.Errorf("second run boundary %s", b2.Status)
				}
			}
		})
	}
}

func logStages(t *testing.T, rep Report) {
	t.Helper()
	for _, s := range rep.Stages {
		t.Logf("  %s/%-11s %-4s %s (%s) %s", s.Level, s.Stage, s.Status, s.Reason, s.Duration.Round(1e6), summarize(s.Failures))
		for _, n := range s.Notes {
			t.Logf("      %s", n)
		}
	}
}

func TestBoundaryBuiltinsSQLite(t *testing.T) {
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout")
	}
	env := CheckEnv(context.Background())
	if ok, why := env.CanRun(StageBuild); !ok {
		t.Skip(why)
	}
	if ok, why := probeSanitizer(context.Background(), NewRunner(), sqlite.Adapter{}); !ok {
		t.Skip(why)
	}
	if os.Getenv("KCOOK_CACHE_DIR") == "" {
		t.Setenv("KCOOK_CACHE_DIR", t.TempDir())
	}
	tmp := t.TempDir()
	ov, err := NewOverlay(src, filepath.Join(tmp, "tree"))
	if err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(tmp, "build")
	if err := os.Mkdir(build, 0o755); err != nil {
		t.Fatal(err)
	}
	fns := []engine.FunctionShape{
		{SQLName: "instr", NArg: 2, Deterministic: true},
		{SQLName: "substr", NArg: 3, Deterministic: true},
		{SQLName: "printf", NArg: -1, Deterministic: true},
		{SQLName: "sum", NArg: 1, Aggregate: true, Window: true, Inverse: true},
		{SQLName: "group_concat", NArg: 2, Aggregate: true, Window: true, Inverse: true},
		{SQLName: "json_quote", NArg: 1, Deterministic: true},
		{SQLName: "unixepoch", NArg: -1, Deterministic: true, TimeDependent: true},
	}
	p := &Pipeline{
		Engine: sqlite.Adapter{}, Env: &env, Testfixture: TestfixtureOptions{Disabled: true},
		Boundary: BoundaryOptions{Enabled: true, Consistency: true},
	}
	rep := p.Run(context.Background(), Input{WS: engine.Workspace{Src: ov.Dir, Build: build}, Base: src, Functions: fns})
	logStages(t, rep)
	for _, s := range []Stage{StageBoundary, StageConsistency} {
		if st := rep.Stage(s); st.Status != StatusPass {
			t.Errorf("%s on upstream built-ins: %s (%s)", s, st.Status, st.Reason)
			for _, f := range st.Failures {
				t.Logf("  %s\n%s", f, f.Raw)
			}
		}
	}
}
