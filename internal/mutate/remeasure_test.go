package mutate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMutantsFromCorpus(t *testing.T) {
	src := sqliteSrc(t)
	c := loadCorpus(t)
	srcs := map[string][]byte{}
	for _, e := range c.Mutants {
		if _, ok := srcs[e.File]; !ok {
			b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(e.File)))
			if err != nil {
				t.Fatal(err)
			}
			srcs[e.File] = b
		}
	}
	ms, err := MutantsFromCorpus(c, corpusDir, srcs)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != len(c.Mutants) {
		t.Fatalf("%d mutants from %d entries", len(ms), len(c.Mutants))
	}
	if _, err := lineColOffset([]byte("a\nb"), 3, 1); err == nil {
		t.Error("line past the end accepted")
	}
}

func TestRemeasure(t *testing.T) {
	if os.Getenv("KCOOK_MUTATE_REMEASURE") != "1" {
		t.Skip("set KCOOK_MUTATE_REMEASURE=1 (and KCOOK_SQLITE_SRC) to re-measure the bench kill rate")
	}
	src := sqliteSrc(t)
	tasks, err := LoadTasks(suitePath, DefaultTasks)
	if err != nil {
		t.Fatal(err)
	}
	work := os.Getenv("KCOOK_MUTATE_WORKDIR")
	if work == "" {
		work = t.TempDir()
	}
	rep, err := Remeasure(context.Background(), Config{Src: src, WorkDir: work, Logf: t.Logf}, corpusDir, tasks)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.Markdown())
	if out := os.Getenv("KCOOK_REMEASURE_OUT"); out != "" {
		if err := rep.WriteFiles(out); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range rep.Problems() {
		t.Error(p)
	}
}
