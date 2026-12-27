package validate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
)

const corpusDir = "../../testdata/validate"

type corpusEntry struct {
	File        string  `json:"file"`
	Verdict     Verdict `json:"verdict"`
	Level       Level   `json:"level"`
	Stage       Stage   `json:"stage"`
	Kind        Kind    `json:"kind"`
	Symbol      string  `json:"symbol"`
	Testfixture *struct {
		Status Status `json:"status"`
		Kind   Kind   `json:"kind"`
	} `json:"testfixture"`
}

type corpus struct {
	Snippets []corpusEntry `json:"snippets"`
	Patches  []corpusEntry `json:"patches"`
	Cases    []SQLCase     `json:"sql_cases"`
	TclTests []string      `json:"tcl_tests"`
}

func loadCorpus(t *testing.T) corpus {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(corpusDir, "corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func check(t *testing.T, e corpusEntry, rep Report) {
	t.Helper()
	for _, s := range rep.Stages {
		t.Logf("  %s/%-11s %-4s %s (%s) %s", s.Level, s.Stage, s.Status, s.Reason, s.Duration.Round(1e6), summarize(s.Failures))
		for _, n := range s.Notes {
			t.Logf("      %s", n)
		}
	}
	if e.Verdict != "" {
		if rep.Verdict != e.Verdict {
			t.Errorf("verdict = %s, want %s; failures: %v", rep.Verdict, e.Verdict, rep.Failures())
		}
		return
	}
	f, ok := rep.FirstFailure()
	if !ok {
		t.Fatalf("not rejected (verdict %s), want %s/%s %s", rep.Verdict, e.Level, e.Stage, e.Kind)
	}
	if f.Level != e.Level || f.Stage != e.Stage || f.Kind != e.Kind || (e.Symbol != "" && f.Symbol != e.Symbol) {
		t.Errorf("rejected as %s/%s %s [%s], want %s/%s %s [%s]\n%s",
			f.Level, f.Stage, f.Kind, f.Symbol, e.Level, e.Stage, e.Kind, e.Symbol, f.Raw)
	}
}

func summarize(fs []Failure) string {
	var parts []string
	for _, f := range fs {
		parts = append(parts, f.String())
		if len(parts) == 3 {
			break
		}
	}
	return strings.Join(parts, "; ")
}

func TestCorpusSnippets(t *testing.T) {
	env := CheckEnv(context.Background())
	if ok, why := env.CanRun(StageSyntax); !ok {
		t.Skip(why)
	}
	dir, err := filepath.Abs(filepath.Join(corpusDir, "snippets"))
	if err != nil {
		t.Fatal(err)
	}
	p := &Pipeline{Engine: sqlite.Adapter{}, Env: &env}
	for _, e := range loadCorpus(t).Snippets {
		t.Run(filepath.Base(e.File), func(t *testing.T) {
			rel := strings.TrimPrefix(e.File, "snippets/")
			rep := p.Run(context.Background(), Input{WS: engine.Workspace{Src: dir}, Changed: []string{rel}})
			check(t, e, rep)
			if b := rep.Stage(StageBuild); b.Status == StatusFail {
				t.Errorf("build must not fail for a snippet: %+v", b)
			}
		})
	}
}

func TestCorpusPatchesSQLite(t *testing.T) {
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout to apply and build the seeded patches")
	}
	env := CheckEnv(context.Background())
	if ok, why := env.CanRun(StageBuild); !ok {
		t.Skip(why)
	}
	c := loadCorpus(t)
	tfReady, tfWhy := env.TestfixtureReady()
	var tclTests []string
	for _, f := range c.TclTests {
		abs, err := filepath.Abs(filepath.Join(corpusDir, f))
		if err != nil {
			t.Fatal(err)
		}
		tclTests = append(tclTests, abs)
	}
	for _, e := range c.Patches {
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
			p := &Pipeline{Engine: sqlite.Adapter{}, Runner: runner, Env: &env, RunAllL3: true}
			rep := p.Run(context.Background(), Input{
				WS: engine.Workspace{Src: ov.Dir, Build: build}, Base: src, Changed: changed, Cases: c.Cases,
				TclTests: tclTests,
			})
			t.Logf("sandbox: %s", rep.Sandbox)
			check(t, e, rep)
			checkTestfixture(t, e, rep, tfReady, tfWhy)
			if ov.Changed("src/date.c") {
				t.Error("overlay changed an untouched file")
			}
		})
	}
}

func checkTestfixture(t *testing.T, e corpusEntry, rep Report, ready bool, why string) {
	t.Helper()
	st := rep.Stage(StageTestfixture)
	var upstream []Failure
	for _, f := range st.Failures {
		if strings.HasPrefix(f.File, "test/") && f.Kind != KindInfra {
			upstream = append(upstream, f)
		}
	}
	if st.Status != StatusSkip {
		t.Logf("upstream test/*.test failures: %d (caught by upstream suite alone: %v)", len(upstream), len(upstream) > 0)
	}
	if e.Testfixture == nil {
		return
	}
	if !ready {
		t.Logf("testfixture expectation not checked: %s", why)
		return
	}
	if st.Status != e.Testfixture.Status {
		t.Fatalf("testfixture stage %s (%s), want %s; failures: %v", st.Status, st.Reason, e.Testfixture.Status, st.Failures)
	}
	if e.Testfixture.Kind != "" {
		if len(st.Failures) == 0 || st.Failures[0].Kind != e.Testfixture.Kind {
			t.Errorf("testfixture failures %v, want first kind %s", st.Failures, e.Testfixture.Kind)
		}
	}
}
