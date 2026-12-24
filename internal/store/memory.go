package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const memorySchemaVersion = 1

const memorySchema = `
CREATE TABLE IF NOT EXISTS memory_schema (version INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS memory_solutions (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  function_key  TEXT NOT NULL,
  sql_name      TEXT NOT NULL,
  category      TEXT NOT NULL,
  sig_shape     TEXT NOT NULL,
  ref_ids       TEXT NOT NULL DEFAULT '[]',
  ref_names     TEXT NOT NULL DEFAULT '[]',
  tool_calls    INTEGER NOT NULL,
  trajectory    TEXT NOT NULL DEFAULT '[]',
  code          TEXT NOT NULL,
  diff          TEXT NOT NULL,
  summary       TEXT NOT NULL DEFAULT '',
  gate          TEXT NOT NULL,
  session_id    TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS memory_solutions_cat ON memory_solutions(category, tool_calls);
CREATE TABLE IF NOT EXISTS memory_fixes (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  kind        TEXT NOT NULL,
  category    TEXT NOT NULL DEFAULT '',
  sql_name    TEXT NOT NULL DEFAULT '',
  failure     TEXT NOT NULL,
  fix         TEXT NOT NULL,
  session_id  TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS memory_fixes_kind ON memory_fixes(kind, created_at);
CREATE TABLE IF NOT EXISTS memory_evictions (
  solution_id  INTEGER NOT NULL,
  sql_name     TEXT NOT NULL,
  reason       TEXT NOT NULL,
  evicted_at   TEXT NOT NULL
);
`

func (s *Store) ensureMemory(ctx context.Context) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memReady {
		return nil
	}
	if err := s.createMemory(ctx); err != nil {
		return err
	}
	s.memReady = true
	return nil
}

func (s *Store) createMemory(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, memorySchema); err != nil {
		return fmt.Errorf("store: memory schema: %w", err)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_schema`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_schema(version) VALUES(?)`, memorySchemaVersion); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MemorySchemaVersion(ctx context.Context) (int, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return 0, err
	}
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT MAX(version) FROM memory_schema`).Scan(&v)
	return v, err
}

type SolutionRecord struct {
	ID          int64     `json:"id"`
	FunctionKey string    `json:"function_key"`
	SQLName     string    `json:"sql_name"`
	Category    string    `json:"category"`
	SigShape    string    `json:"sig_shape"`
	RefIDs      []string  `json:"ref_ids"`
	RefNames    []string  `json:"ref_names"`
	ToolCalls   int       `json:"tool_calls"`
	Trajectory  []string  `json:"trajectory"`
	Code        string    `json:"code"`
	Diff        string    `json:"diff"`
	Summary     string    `json:"summary"`
	Gate        string    `json:"gate"`
	SessionID   string    `json:"session_id"`
	CreatedAt   time.Time `json:"created_at"`
}

type FixRecord struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Category  string    `json:"category"`
	SQLName   string    `json:"sql_name"`
	Failure   string    `json:"failure"`
	Fix       string    `json:"fix"`
	SessionID string    `json:"session_id"`
	CreatedAt time.Time `json:"created_at"`
}

type Eviction struct {
	SolutionID int64     `json:"solution_id"`
	SQLName    string    `json:"sql_name"`
	Reason     string    `json:"reason"`
	EvictedAt  time.Time `json:"evicted_at"`
}

var ErrNoSolution = errors.New("store: no such memory solution")

func jsonList(xs []string) (string, error) {
	if xs == nil {
		xs = []string{}
	}
	b, err := json.Marshal(xs)
	return string(b), err
}

func (s *Store) InsertSolution(ctx context.Context, r SolutionRecord) (int64, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return 0, err
	}
	if r.SQLName == "" || r.Category == "" || r.Code == "" || r.Gate == "" {
		return 0, errors.New("store: solution needs sql_name, category, code and gate")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	ids, err := jsonList(r.RefIDs)
	if err != nil {
		return 0, err
	}
	names, err := jsonList(r.RefNames)
	if err != nil {
		return 0, err
	}
	traj, err := jsonList(r.Trajectory)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO memory_solutions(function_key, sql_name, category, sig_shape, ref_ids, ref_names,
		tool_calls, trajectory, code, diff, summary, gate, session_id, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.FunctionKey, r.SQLName, r.Category, r.SigShape, ids, names, r.ToolCalls, traj, r.Code, r.Diff, r.Summary,
		r.Gate, r.SessionID, fmtTime(r.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: insert solution %s: %w", r.SQLName, err)
	}
	return res.LastInsertId()
}

const solutionCols = `id, function_key, sql_name, category, sig_shape, ref_ids, ref_names, tool_calls, trajectory, code, diff, summary, gate, session_id, created_at`

func scanSolution(row scanner) (SolutionRecord, error) {
	var r SolutionRecord
	var ids, names, traj, created string
	if err := row.Scan(&r.ID, &r.FunctionKey, &r.SQLName, &r.Category, &r.SigShape, &ids, &names, &r.ToolCalls, &traj,
		&r.Code, &r.Diff, &r.Summary, &r.Gate, &r.SessionID, &created); err != nil {
		return r, err
	}
	for _, p := range []struct {
		raw string
		dst *[]string
	}{{ids, &r.RefIDs}, {names, &r.RefNames}, {traj, &r.Trajectory}} {
		if err := json.Unmarshal([]byte(p.raw), p.dst); err != nil {
			return r, fmt.Errorf("store: solution %d: %w", r.ID, err)
		}
	}
	var err error
	r.CreatedAt, err = parseTime(created)
	return r, err
}

func (s *Store) querySolutions(ctx context.Context, where string, args ...any) ([]SolutionRecord, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return nil, err
	}
	q := `SELECT ` + solutionCols + ` FROM memory_solutions`
	if where != "" {
		q += " WHERE " + where
	}
	q += " ORDER BY tool_calls, id"
	return queryAll(ctx, s.db, scanSolution, q, args...)
}

func (s *Store) SolutionsByCategory(ctx context.Context, category string) ([]SolutionRecord, error) {
	return s.querySolutions(ctx, "category = ?", category)
}

func (s *Store) AllSolutions(ctx context.Context) ([]SolutionRecord, error) {
	return s.querySolutions(ctx, "")
}

func (s *Store) GetSolution(ctx context.Context, id int64) (SolutionRecord, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return SolutionRecord{}, err
	}
	r, err := scanSolution(s.db.QueryRowContext(ctx, `SELECT `+solutionCols+` FROM memory_solutions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("%w: %d", ErrNoSolution, id)
	}
	return r, err
}

func (s *Store) EvictSolution(ctx context.Context, id int64, reason string) error {
	if err := s.ensureMemory(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("store: eviction needs a reason")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT sql_name FROM memory_solutions WHERE id = ?`, id).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %d", ErrNoSolution, id)
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM memory_solutions WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_evictions(solution_id, sql_name, reason, evicted_at) VALUES(?,?,?,?)`,
		id, name, reason, fmtTime(time.Now())); err != nil {
		return err
	}
	return tx.Commit()
}

func scanEviction(row scanner) (Eviction, error) {
	var e Eviction
	var at string
	if err := row.Scan(&e.SolutionID, &e.SQLName, &e.Reason, &at); err != nil {
		return e, err
	}
	var err error
	e.EvictedAt, err = parseTime(at)
	return e, err
}

func (s *Store) Evictions(ctx context.Context) ([]Eviction, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return nil, err
	}
	return queryAll(ctx, s.db, scanEviction, `SELECT solution_id, sql_name, reason, evicted_at FROM memory_evictions ORDER BY rowid`)
}

func (s *Store) InsertFix(ctx context.Context, f FixRecord) (int64, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return 0, err
	}
	if f.Kind == "" || f.Fix == "" {
		return 0, errors.New("store: fix needs a kind and a fix")
	}
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO memory_fixes(kind, category, sql_name, failure, fix, session_id, created_at)
		VALUES(?,?,?,?,?,?,?)`, f.Kind, f.Category, f.SQLName, f.Failure, f.Fix, f.SessionID, fmtTime(f.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: insert fix: %w", err)
	}
	return res.LastInsertId()
}

func scanFix(row scanner) (FixRecord, error) {
	var f FixRecord
	var at string
	if err := row.Scan(&f.ID, &f.Kind, &f.Category, &f.SQLName, &f.Failure, &f.Fix, &f.SessionID, &at); err != nil {
		return f, err
	}
	var err error
	f.CreatedAt, err = parseTime(at)
	return f, err
}

func (s *Store) FixesByKind(ctx context.Context, kind string, limit int) ([]FixRecord, error) {
	if err := s.ensureMemory(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = -1
	}
	return queryAll(ctx, s.db, scanFix, `SELECT id, kind, category, sql_name, failure, fix, session_id, created_at
		FROM memory_fixes WHERE kind = ? ORDER BY created_at DESC, id DESC LIMIT ?`, kind, limit)
}
