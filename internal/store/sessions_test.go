package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeStore(t, s) })
	return s
}

func closeStore(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}

func TestSchemaOrder(t *testing.T) {
	if len(schema) != 2 || schema[1] != sessionsSchema {
		t.Fatalf("schema has %d entries; sessions must be v2 (index 1)", len(schema))
	}
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMigrationFromV1KeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "k.db")

	full := schema
	schema = full[:1]
	old, err := Open(ctx, path)
	schema = full
	if err != nil {
		t.Fatal(err)
	}
	ix := index.NewFromParts("/repo", []index.File{{Path: "f.c", Lang: index.LangC, Hash: "h", Bytes: 1, Lines: 1}}, nil, nil, nil)
	regs := []engine.Registration{{SQLName: "a", Macro: "FUNCTION", Table: "aBuiltinFunc", File: "f.c", Line: 1}}
	if err := old.SaveIndex(ctx, "sqlite", ix, regs); err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, old.db); v != 1 {
		t.Fatalf("v1 db at version %d", v)
	}
	closeStore(t, old)

	for i := range 2 {
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if v := userVersion(t, s.db); v != 2 {
			t.Errorf("open %d: version %d, want 2", i, v)
		}
		got, err := s.LoadIndex(ctx, "/repo")
		if err != nil || len(got.Registrations) != 1 || len(got.Index.Files) != 1 {
			t.Fatalf("open %d: M1 data lost: %v %+v", i, err, got)
		}
		if i == 0 {
			if err := s.CreateSession(ctx, Session{ID: "s1", RepoID: "r"}); err != nil {
				t.Fatal(err)
			}
		} else if _, err := s.GetSession(ctx, "s1"); err != nil {
			t.Errorf("session lost on reopen: %v", err)
		}
		closeStore(t, s)
	}
}

func TestSessionsSchemaIdempotent(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, Session{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(sessionsSchema); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if _, err := s.GetSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
}

func TestReindexKeepsSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ix := index.NewFromParts("/repo", nil, nil, nil, nil)
	if err := s.SaveIndex(ctx, "sqlite", ix, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "s1", RepoID: "abc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendStep(ctx, Step{SessionID: "s1", Op: "llm"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveIndex(ctx, "sqlite", ix, nil); err != nil {
		t.Fatal(err)
	}
	log, err := s.LoadSession(ctx, "s1")
	if err != nil || len(log.Steps) != 1 {
		t.Fatalf("session after re-index: %v %+v", err, log)
	}
}

func TestSessionRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 123456789, time.UTC)
	sess := Session{ID: "s1", RepoID: "abc", WorkspaceRoot: "/w/s1", Branch: "kcook/s1", BaseCommit: "deadbeef", CreatedAt: t0}
	if err := s.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, sess); err == nil {
		t.Error("duplicate ID: want error")
	}
	if err := s.CreateSession(ctx, Session{ID: "bad", Status: "done"}); err == nil {
		t.Error("bad status: want error")
	}

	usd := 0.0125
	steps := []Step{
		{SessionID: "s1", Op: "llm", CassetteKey: "k1", Model: "m", Usage: llm.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 5}, USD: &usd, Duration: 1500 * time.Millisecond, CreatedAt: t0.Add(time.Second)},
		{SessionID: "s1", Op: "validate", Duration: 30 * time.Second, Error: "", CreatedAt: t0.Add(2 * time.Second)},
	}
	for i, st := range steps {
		seq, err := s.AppendStep(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if seq != int64(i+1) {
			t.Errorf("seq = %d, want %d", seq, i+1)
		}
		steps[i].Seq = seq
	}
	if _, err := s.AppendStep(ctx, Step{SessionID: "nope", Op: "llm"}); err == nil {
		t.Error("step for unknown session: want foreign key error")
	}
	vals := []Validation{
		{SessionID: "s1", Seq: 2, Stage: "syntax", Verdict: "pass"},
		{SessionID: "s1", Seq: 2, Stage: "build", Verdict: "fail", Kind: "undeclared_identifier", Detail: json.RawMessage(`{"line":12}`)},
	}
	for _, v := range vals {
		if err := s.AddValidation(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddValidation(ctx, Validation{SessionID: "s1", Seq: 9, Stage: "sql", Verdict: "pass"}); err == nil {
		t.Error("validation for unknown step: want foreign key error")
	}
	if err := s.AddValidation(ctx, Validation{SessionID: "s1", Seq: 2, Stage: "sql", Verdict: "pass", Detail: json.RawMessage(`{`)}); err == nil {
		t.Error("invalid detail JSON: want error")
	}
	end := t0.Add(time.Minute)
	if err := s.EndSession(ctx, "s1", SessionFailed, end); err != nil {
		t.Fatal(err)
	}
	if err := s.EndSession(ctx, "nope", SessionFailed, end); !errors.Is(err, ErrNoSession) {
		t.Errorf("end unknown: %v", err)
	}

	log, err := s.LoadSession(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if log.Session.Status != SessionFailed || !log.Session.EndedAt.Equal(end) || !log.Session.CreatedAt.Equal(t0) || log.Session.BaseCommit != "deadbeef" {
		t.Errorf("session = %+v", log.Session)
	}
	if len(log.Steps) != 2 {
		t.Fatalf("steps = %+v", log.Steps)
	}
	g := log.Steps[0]
	if g.Usage != steps[0].Usage || *g.USD != usd || g.Duration != steps[0].Duration || !g.CreatedAt.Equal(steps[0].CreatedAt) || g.CassetteKey != "k1" {
		t.Errorf("step 1 = %+v", g)
	}
	if log.Steps[1].USD != nil {
		t.Error("unpriced step must keep USD nil")
	}
	if len(log.Validations) != 2 || log.Validations[1].Kind != "undeclared_identifier" || string(log.Validations[1].Detail) != `{"line":12}` || string(log.Validations[0].Detail) != `{}` {
		t.Errorf("validations = %+v", log.Validations)
	}
	if _, err := s.LoadSession(ctx, "nope"); !errors.Is(err, ErrNoSession) {
		t.Errorf("load unknown: %v", err)
	}
	list, err := s.ListSessions(ctx)
	if err != nil || len(list) != 1 {
		t.Errorf("list = %v %+v", err, list)
	}
}

func TestStepRecorder(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, Session{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	u := llm.Usage{InputTokens: 1000, OutputTokens: 200}
	fake := llm.NewFake(
		llm.Reply("secret reply body", u),
		llm.FakeStep{Err: errors.New("http 500")},
		llm.Reply("ok", u),
	)
	var errs []error
	rec := s.StepRecorder(ctx, "s1", StepRecorderOptions{Prices: llm.PlaceholderPrices(), OnError: func(e error) { errs = append(errs, e) }})
	c := llm.Observe(fake, rec)
	req := llm.Request{Model: llm.PlaceholderModel, Messages: []llm.Message{{Role: llm.RoleUser, Content: "secret prompt body"}}, MaxTokens: 10}
	for i := range 3 {
		if i == 2 {
			req.Model = "unpriced-model"
		}
		_, _ = c.Complete(ctx, req)
	}
	_, _ = c.Complete(ctx, req)

	steps, err := s.Steps(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 4 || len(errs) != 0 {
		t.Fatalf("steps = %+v, errs = %v", steps, errs)
	}
	key, _ := llm.RequestKey(llm.Request{Model: llm.PlaceholderModel, Messages: req.Messages, MaxTokens: 10})
	if steps[0].CassetteKey != key || steps[0].Op != "llm" || steps[0].Model != llm.PlaceholderModel || steps[0].Usage != u {
		t.Errorf("step 1 = %+v", steps[0])
	}
	if steps[0].USD == nil || fmt.Sprintf("%.6f", *steps[0].USD) != "0.020000" {
		t.Errorf("step 1 usd = %v", steps[0].USD)
	}
	if steps[1].Error != "http 500" || steps[1].USD != nil {
		t.Errorf("sent-but-failed call: %+v (cost must be unknown)", steps[1])
	}
	if steps[2].USD != nil {
		t.Errorf("unpriced model: usd = %v", *steps[2].USD)
	}
	if steps[3].USD == nil || *steps[3].USD != 0 || steps[3].Error == "" {
		t.Errorf("not-sent call: %+v", steps[3])
	}

	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM steps WHERE usage_json LIKE '%secret%' OR error LIKE '%secret%' OR cassette_key LIKE '%secret%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("bodies stored: %v %d", err, n)
	}

	bad := s.StepRecorder(ctx, "missing-session", StepRecorderOptions{OnError: func(e error) { errs = append(errs, e) }})
	bad(llm.Call{})
	if len(errs) != 1 {
		t.Errorf("errs = %v", errs)
	}
}

func TestStepRecorderConcurrent(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, Session{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var errs []error
	rec := s.StepRecorder(ctx, "s1", StepRecorderOptions{OnError: func(e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() }})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { rec(llm.Call{Key: strconv.Itoa(i), Started: time.Now()}) })
	}
	wg.Wait()
	steps, err := s.Steps(ctx, "s1")
	if err != nil || len(errs) != 0 || len(steps) != 20 {
		t.Fatalf("steps = %d, err = %v, errs = %v", len(steps), err, errs)
	}
	for i, st := range steps {
		if st.Seq != int64(i+1) {
			t.Errorf("seq %d at %d: sequence has gaps or duplicates", st.Seq, i)
		}
	}
}
