package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestMemoryTablesAreAdditive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "k.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "s1", RepoID: "r", WorkspaceRoot: "/w", Branch: "kcook/s1", BaseCommit: "c"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.MemorySchemaVersion(ctx)
	if err != nil || v != memorySchemaVersion {
		t.Fatalf("memory schema version %d, %v", v, err)
	}
	if uv := userVersion(t, s.db); uv != len(schema) {
		t.Fatalf("user_version changed to %d", uv)
	}
	closeStore(t, s)

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore(t, s)
	if _, err := s.GetSession(ctx, "s1"); err != nil {
		t.Fatalf("session lost: %v", err)
	}
	if v, _ := s.MemorySchemaVersion(ctx); v != memorySchemaVersion {
		t.Fatalf("version after reopen %d", v)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memory_schema`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("memory_schema rows %d %v", n, err)
	}
}

func TestSolutionsFixesEvictions(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.InsertSolution(ctx, SolutionRecord{SQLName: "x"}); err == nil {
		t.Fatal("incomplete solution accepted")
	}
	id1, err := s.InsertSolution(ctx, SolutionRecord{
		FunctionKey: "instr/2:text,text->integer", SQLName: "instr", Category: "scalar",
		SigShape: "2:text,text->integer", RefIDs: []string{"a1"}, RefNames: []string{"sqlite3_value_text"}, ToolCalls: 7,
		Trajectory: []string{"characterize", "plan", "synthesize", "validate"}, Code: "static void f(){}", Diff: "d", Gate: "L3", SessionID: "s",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSolution(ctx, SolutionRecord{SQLName: "hex", Category: "scalar", ToolCalls: 3, Code: "c", Gate: "L3"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SolutionsByCategory(ctx, "scalar")
	if err != nil || len(got) != 2 || got[0].SQLName != "hex" || got[1].Trajectory[2] != "synthesize" || got[1].RefNames[0] != "sqlite3_value_text" {
		t.Fatalf("by category: %+v %v", got, err)
	}
	if err := s.EvictSolution(ctx, id1, ""); err == nil {
		t.Fatal("eviction without reason accepted")
	}
	if err := s.EvictSolution(ctx, id1, "failed revalidation at L3"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSolution(ctx, id1); !errors.Is(err, ErrNoSolution) {
		t.Fatalf("evicted solution still there: %v", err)
	}
	if err := s.EvictSolution(ctx, id1, "again"); !errors.Is(err, ErrNoSolution) {
		t.Fatalf("double eviction: %v", err)
	}
	ev, err := s.Evictions(ctx)
	if err != nil || len(ev) != 1 || ev[0].SQLName != "instr" {
		t.Fatalf("evictions %+v %v", ev, err)
	}

	for i, f := range []FixRecord{{Kind: "undeclared_identifier", Failure: "a", Fix: "x"}, {Kind: "wrong_result", Failure: "b", Fix: "y"}, {Kind: "undeclared_identifier", Failure: "c", Fix: "z"}} {
		if _, err := s.InsertFix(ctx, f); err != nil {
			t.Fatalf("fix %d: %v", i, err)
		}
	}
	fx, err := s.FixesByKind(ctx, "undeclared_identifier", 1)
	if err != nil || len(fx) != 1 || fx[0].Failure != "c" {
		t.Fatalf("fixes %+v %v", fx, err)
	}
	if all, _ := s.FixesByKind(ctx, "undeclared_identifier", 0); len(all) != 2 {
		t.Fatalf("unlimited fixes: %d", len(all))
	}
}
