package characterize

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/clangref"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
)

func TestSQLiteContextRecall(t *testing.T) {
	srcRoot := os.Getenv("KCOOK_SQLITE_SRC")
	if srcRoot == "" {
		t.Skip("KCOOK_SQLITE_SRC not set")
	}
	ctx := context.Background()
	modRoot, _ := filepath.Abs("../..")

	start := time.Now()
	ix, err := index.Build(ctx, srcRoot, index.Options{})
	if err != nil {
		t.Fatal(err)
	}
	regs, err := sqlite.Adapter{}.Registrations(ix)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("index: %d symbols, %d edges, %d registrations in %v", len(ix.Symbols), len(ix.Edges), len(regs), time.Since(start))

	cache := os.Getenv("KCOOK_CLANGREF_CACHE")
	if cache == "" {
		cache = filepath.Join(modRoot, ".kcook", "clangref")
	}
	g, err := clangref.Build(ctx, clangref.SQLiteOptions(srcRoot, cache))
	if err != nil {
		t.Skipf("clangref unavailable: %v", err)
	}
	res, err := MeasureRecall(RecallInput{
		Index: ix, Registrations: regs, Graph: g, Source: NewDirSource(srcRoot),
		Suite: filepath.Join(modRoot, "testdata/bench/masked.json"), Logf: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range res.Leaks {
		t.Error(l)
	}
	if err := res.WriteFiles(filepath.Join(modRoot, "testdata/characterize")); err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Summary {
		t.Logf("%-14s %v", s.Strategy, s.MeanRecall)
	}
}
