package mutate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/validate"
)

const (
	corpusDir = "../../testdata/mutate"
	suitePath = "../../testdata/bench/masked.json"
)

func loadCorpus(t *testing.T) *Corpus {
	t.Helper()
	c, err := Load(corpusDir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCorpusConsistent(t *testing.T) {
	c := loadCorpus(t)
	ids := map[string]bool{}
	survivors := map[string]bool{}
	type counts struct{ comp, killed, surv, eq, dup int }
	by := map[string]*counts{}
	get := func(task string) *counts {
		if by[task] == nil {
			by[task] = &counts{}
		}
		return by[task]
	}
	for _, e := range c.Mutants {
		if ids[e.ID] {
			t.Errorf("duplicate id %s", e.ID)
		}
		ids[e.ID] = true
		if !e.Compiles {
			t.Errorf("%s: non-compiling mutant in mutants", e.ID)
		}
		if e.Diff != DiffPath(e.ID) {
			t.Errorf("%s: diff path %s", e.ID, e.Diff)
		}
		if _, err := os.Stat(filepath.Join(corpusDir, e.Diff)); err != nil {
			t.Errorf("%s: %v", e.ID, err)
		}
		switch {
		case e.Status == string(Killed) && e.BenchKilled && len(e.KilledBy) > 0 && e.KillKind != "":
		case e.Status == string(Survived) && !e.BenchKilled && len(e.KilledBy) == 0:
			survivors[e.ID] = true
		default:
			t.Errorf("%s: inconsistent status %s / bench_killed %v / killed_by %v", e.ID, e.Status, e.BenchKilled, e.KilledBy)
		}
		if (e.Equivalent || e.DuplicateOf != "") && e.BenchKilled {
			t.Errorf("%s: killed mutant marked equivalent/duplicate", e.ID)
		}
		k := get(e.Task)
		k.comp++
		if e.BenchKilled {
			k.killed++
		} else {
			k.surv++
		}
		if e.Equivalent {
			k.eq++
		}
		if e.DuplicateOf != "" {
			k.dup++
		}
	}
	for _, e := range c.Mutants {
		if e.DuplicateOf != "" && !survivors[e.DuplicateOf] {
			t.Errorf("%s: duplicate_of %s is not a survivor", e.ID, e.DuplicateOf)
		}
	}
	for _, r := range c.Rejected {
		if ids[r.ID] {
			t.Errorf("%s both compiling and rejected", r.ID)
		}
		ids[r.ID] = true
	}
	for _, s := range c.Functions {
		k := get(s.Task)
		if s.Compiling != k.comp || s.Killed != k.killed || s.Survived != k.surv || s.Equivalent != k.eq || s.Duplicates != k.dup {
			t.Errorf("%s: summary %+v does not match mutants %+v", s.Task, s, *k)
		}
		if s.Generated < s.Compiling || s.Candidates < s.Generated {
			t.Errorf("%s: candidates %d < generated %d < compiling %d violated", s.Task, s.Candidates, s.Generated, s.Compiling)
		}
	}
	if gen := len(c.Mutants) + len(c.Rejected); gen != c.Total.Generated {
		t.Errorf("total generated %d, but %d mutants + rejected", c.Total.Generated, gen)
	}
	files, _ := filepath.Glob(filepath.Join(corpusDir, "diffs", "*.diff"))
	if len(files) != len(c.Mutants) {
		t.Errorf("%d diff files for %d mutants", len(files), len(c.Mutants))
	}
	if len(c.Baseline) != 0 {
		t.Errorf("bench cases fail on the unmutated build: %+v", c.Baseline)
	}
	t.Logf("\n%s", c.Table())
}

func sqliteSrc(t *testing.T) string {
	src := os.Getenv("KCOOK_SQLITE_SRC")
	if src == "" {
		t.Skip("set KCOOK_SQLITE_SRC to a SQLite 3.55.0 checkout")
	}
	abs, err := filepath.Abs(src)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestCorpusAgainstSource(t *testing.T) {
	src := sqliteSrc(t)
	c := loadCorpus(t)
	tasks, err := LoadTasks(suitePath, DefaultTasks)
	if err != nil {
		t.Fatal(err)
	}
	p, err := MakePlan(src, tasks, c.PerOperator)
	if err != nil {
		t.Fatal(err)
	}
	planned := map[string]Mutant{}
	for _, m := range p.Mutants {
		planned[m.ID] = m
	}
	listed := map[string]bool{}
	for _, r := range c.Rejected {
		listed[r.ID] = true
	}
	for _, s := range c.Functions {
		if s.Candidates != p.Candidates[s.Task] {
			t.Errorf("%s: %d candidates, regenerated %d", s.Task, s.Candidates, p.Candidates[s.Task])
		}
	}
	ov, err := validate.NewOverlay(src, filepath.Join(t.TempDir(), "tree"))
	if err != nil {
		t.Fatal(err)
	}
	runner := validate.NewRunner()
	runner.Mode = validate.SandboxNone
	for _, e := range c.Mutants {
		listed[e.ID] = true
		m, ok := planned[e.ID]
		if !ok {
			t.Errorf("%s: not generated from the source any more", e.ID)
			continue
		}
		if m.Operator != e.Operator || m.Line != e.Line || m.Col != e.Col || m.Original != e.Original || m.Mutated != e.Mutated || m.Callback != e.Callback || m.File != e.File {
			t.Errorf("%s: corpus entry differs from regenerated mutant", e.ID)
		}
		d, err := os.ReadFile(filepath.Join(corpusDir, e.Diff))
		if err != nil {
			t.Fatal(err)
		}
		orig := p.Srcs[m.File]
		if string(d) != m.Diff(orig) {
			t.Errorf("%s: stored diff differs from regenerated diff", e.ID)
		}
		if err := ov.WriteFile(m.File, orig); err != nil {
			t.Fatal(err)
		}
		if _, err := ov.ApplyPatch(context.Background(), runner, d); err != nil {
			t.Errorf("%s: %v", e.ID, err)
			continue
		}
		got, err := os.ReadFile(filepath.Join(ov.Dir, filepath.FromSlash(m.File)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(m.Apply(orig)) {
			t.Errorf("%s: patched file differs from the mutant", e.ID)
		}
	}
	for id := range planned {
		if !listed[id] {
			t.Errorf("%s: generated but not in the corpus", id)
		}
	}
}

func TestUpdateCorpus(t *testing.T) {
	if os.Getenv("KCOOK_MUTATE_UPDATE") != "1" {
		t.Skip("set KCOOK_MUTATE_UPDATE=1 to rebuild the mutant corpus")
	}
	src := sqliteSrc(t)
	ids := DefaultTasks
	if v := os.Getenv("KCOOK_MUTATE_TASKS"); v != "" {
		ids = strings.Split(v, ",")
	}
	out := corpusDir
	if v := os.Getenv("KCOOK_MUTATE_OUT"); v != "" {
		out = v
	}
	work := os.Getenv("KCOOK_MUTATE_WORKDIR")
	if work == "" {
		work = t.TempDir()
	}
	cfg := Config{Src: src, WorkDir: work, Logf: t.Logf}
	if b := os.Getenv("KCOOK_MUTATE_BUDGET"); b != "" {
		var err error
		if cfg.Budget, err = time.ParseDuration(b); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	c, p, err := Rebuild(context.Background(), cfg, suitePath, ids, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d mutants built in %s\n%s", len(p.Mutants), time.Since(start).Round(time.Second), c.Table())
}
