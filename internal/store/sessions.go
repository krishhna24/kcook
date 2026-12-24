package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

const sessionsSchema = `
CREATE TABLE IF NOT EXISTS sessions (
  id             TEXT PRIMARY KEY,
  repo_id        TEXT NOT NULL,
  workspace_root TEXT NOT NULL,
  branch         TEXT NOT NULL,
  base_commit    TEXT NOT NULL,
  status         TEXT NOT NULL CHECK (status IN ('running','succeeded','failed','aborted')),
  created_at     TEXT NOT NULL,
  ended_at       TEXT
);
CREATE INDEX IF NOT EXISTS sessions_repo ON sessions(repo_id, created_at);
CREATE TABLE IF NOT EXISTS steps (
  session_id   TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  seq          INTEGER NOT NULL,
  op           TEXT NOT NULL,
  cassette_key TEXT NOT NULL DEFAULT '',
  model        TEXT NOT NULL DEFAULT '',
  usage_json   TEXT NOT NULL DEFAULT '{}',
  usd          REAL,
  duration_ms  INTEGER NOT NULL DEFAULT 0,
  error        TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  PRIMARY KEY (session_id, seq)
);
CREATE TABLE IF NOT EXISTS validations (
  session_id  TEXT NOT NULL,
  seq         INTEGER NOT NULL,
  stage       TEXT NOT NULL,
  verdict     TEXT NOT NULL,
  kind        TEXT NOT NULL DEFAULT '',
  detail_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (session_id, seq, stage),
  FOREIGN KEY (session_id, seq) REFERENCES steps(session_id, seq) ON DELETE CASCADE
);
`

type SessionStatus string

const (
	SessionRunning   SessionStatus = "running"
	SessionSucceeded SessionStatus = "succeeded"
	SessionFailed    SessionStatus = "failed"
	SessionAborted   SessionStatus = "aborted"
)

var ErrNoSession = errors.New("store: no such session")

type Session struct {
	ID            string        `json:"id"`
	RepoID        string        `json:"repo_id"`
	WorkspaceRoot string        `json:"workspace_root"`
	Branch        string        `json:"branch"`
	BaseCommit    string        `json:"base_commit"`
	Status        SessionStatus `json:"status"`
	CreatedAt     time.Time     `json:"created_at"`
	EndedAt       *time.Time    `json:"ended_at,omitempty"`
}

type Step struct {
	SessionID   string        `json:"session_id"`
	Seq         int64         `json:"seq"`
	Op          string        `json:"op"`
	CassetteKey string        `json:"cassette_key,omitempty"`
	Model       string        `json:"model,omitempty"`
	Usage       llm.Usage     `json:"usage"`
	USD         *float64      `json:"usd,omitempty"`
	Duration    time.Duration `json:"duration_ns"`
	Error       string        `json:"error,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
}

type Validation struct {
	SessionID string          `json:"session_id"`
	Seq       int64           `json:"seq"`
	Stage     string          `json:"stage"`
	Verdict   string          `json:"verdict"`
	Kind      string          `json:"kind,omitempty"`
	Detail    json.RawMessage `json:"detail,omitempty"`
}

type SessionLog struct {
	Session     Session      `json:"session"`
	Steps       []Step       `json:"steps"`
	Validations []Validation `json:"validations"`
}

const timeLayout = time.RFC3339Nano

func fmtTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) { return time.Parse(timeLayout, s) }

func validStatus(s SessionStatus) bool {
	switch s {
	case SessionRunning, SessionSucceeded, SessionFailed, SessionAborted:
		return true
	}
	return false
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	if sess.ID == "" {
		return errors.New("store: session ID is required")
	}
	if sess.Status == "" {
		sess.Status = SessionRunning
	}
	if !validStatus(sess.Status) {
		return fmt.Errorf("store: invalid session status %q", sess.Status)
	}
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now()
	}
	var ended any
	if sess.EndedAt != nil {
		ended = fmtTime(*sess.EndedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(id, repo_id, workspace_root, branch, base_commit, status, created_at, ended_at)
		VALUES(?,?,?,?,?,?,?,?)`, sess.ID, sess.RepoID, sess.WorkspaceRoot, sess.Branch, sess.BaseCommit,
		string(sess.Status), fmtTime(sess.CreatedAt), ended)
	if err != nil {
		return fmt.Errorf("store: create session %s: %w", sess.ID, err)
	}
	return nil
}

func (s *Store) EndSession(ctx context.Context, id string, status SessionStatus, at time.Time) error {
	if !validStatus(status) || status == SessionRunning {
		return fmt.Errorf("store: invalid final status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET status = ?, ended_at = ? WHERE id = ?`, string(status), fmtTime(at), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrNoSession, id)
	}
	return nil
}

func scanSession(row scanner) (Session, error) {
	var sess Session
	var status, created string
	var ended sql.NullString
	if err := row.Scan(&sess.ID, &sess.RepoID, &sess.WorkspaceRoot, &sess.Branch, &sess.BaseCommit, &status, &created, &ended); err != nil {
		return sess, err
	}
	sess.Status = SessionStatus(status)
	var err error
	if sess.CreatedAt, err = parseTime(created); err != nil {
		return sess, err
	}
	if ended.Valid {
		t, err := parseTime(ended.String)
		if err != nil {
			return sess, err
		}
		sess.EndedAt = &t
	}
	return sess, nil
}

const sessionCols = `id, repo_id, workspace_root, branch, base_commit, status, created_at, ended_at`

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	sess, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return sess, fmt.Errorf("%w: %s", ErrNoSession, id)
	}
	return sess, err
}

func (s *Store) ListSessions(ctx context.Context) ([]Session, error) {
	return queryAll(ctx, s.db, scanSession, `SELECT `+sessionCols+` FROM sessions ORDER BY created_at DESC, id`)
}

func (s *Store) AppendStep(ctx context.Context, st Step) (int64, error) {
	if st.Op == "" {
		return 0, errors.New("store: step op is required")
	}
	if st.CreatedAt.IsZero() {
		st.CreatedAt = time.Now()
	}
	usage, err := json.Marshal(st.Usage)
	if err != nil {
		return 0, err
	}
	var usd any
	if st.USD != nil {
		usd = *st.USD
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer rollback(tx)
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM steps WHERE session_id = ?`, st.SessionID).Scan(&seq); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO steps(session_id, seq, op, cassette_key, model, usage_json, usd, duration_ms, error, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, st.SessionID, seq, st.Op, st.CassetteKey, st.Model, string(usage), usd,
		st.Duration.Milliseconds(), st.Error, fmtTime(st.CreatedAt)); err != nil {
		return 0, fmt.Errorf("store: append step to %s: %w", st.SessionID, err)
	}
	return seq, tx.Commit()
}

func (s *Store) Steps(ctx context.Context, sessionID string) ([]Step, error) {
	scan := func(row scanner) (Step, error) {
		st := Step{SessionID: sessionID}
		var usage, created string
		var usd sql.NullFloat64
		var ms int64
		if err := row.Scan(&st.Seq, &st.Op, &st.CassetteKey, &st.Model, &usage, &usd, &ms, &st.Error, &created); err != nil {
			return st, err
		}
		if err := json.Unmarshal([]byte(usage), &st.Usage); err != nil {
			return st, fmt.Errorf("store: step %d usage: %w", st.Seq, err)
		}
		if usd.Valid {
			st.USD = &usd.Float64
		}
		st.Duration = time.Duration(ms) * time.Millisecond
		var err error
		st.CreatedAt, err = parseTime(created)
		return st, err
	}
	return queryAll(ctx, s.db, scan, `SELECT seq, op, cassette_key, model, usage_json, usd, duration_ms, error, created_at
		FROM steps WHERE session_id = ? ORDER BY seq`, sessionID)
}

func (s *Store) AddValidation(ctx context.Context, v Validation) error {
	if v.Stage == "" || v.Verdict == "" {
		return errors.New("store: validation stage and verdict are required")
	}
	detail := "{}"
	if len(v.Detail) > 0 {
		if !json.Valid(v.Detail) {
			return errors.New("store: validation detail is not valid JSON")
		}
		detail = string(v.Detail)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO validations(session_id, seq, stage, verdict, kind, detail_json) VALUES(?,?,?,?,?,?)`,
		v.SessionID, v.Seq, v.Stage, v.Verdict, v.Kind, detail)
	if err != nil {
		return fmt.Errorf("store: add validation %s/%d/%s: %w", v.SessionID, v.Seq, v.Stage, err)
	}
	return nil
}

func (s *Store) Validations(ctx context.Context, sessionID string) ([]Validation, error) {
	scan := func(row scanner) (Validation, error) {
		v := Validation{SessionID: sessionID}
		var detail string
		err := row.Scan(&v.Seq, &v.Stage, &v.Verdict, &v.Kind, &detail)
		v.Detail = json.RawMessage(detail)
		return v, err
	}
	return queryAll(ctx, s.db, scan, `SELECT seq, stage, verdict, kind, detail_json FROM validations
		WHERE session_id = ? ORDER BY seq, rowid`, sessionID)
}

func (s *Store) LoadSession(ctx context.Context, id string) (*SessionLog, error) {
	sess, err := s.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	steps, err := s.Steps(ctx, id)
	if err != nil {
		return nil, err
	}
	vals, err := s.Validations(ctx, id)
	if err != nil {
		return nil, err
	}
	return &SessionLog{Session: sess, Steps: steps, Validations: vals}, nil
}

type StepRecorderOptions struct {
	Op      string
	Prices  llm.PriceTable
	OnError func(error)
}

func (s *Store) StepRecorder(ctx context.Context, sessionID string, o StepRecorderOptions) func(llm.Call) {
	if o.Op == "" {
		o.Op = "llm"
	}
	return func(c llm.Call) {
		st := Step{
			SessionID:   sessionID,
			Op:          o.Op,
			CassetteKey: c.Key,
			Model:       c.Response.Model,
			Usage:       c.Response.Usage,
			Duration:    c.Duration,
			CreatedAt:   c.Started,
		}
		if st.Model == "" {
			st.Model = c.Request.Model
		}
		if c.Err != nil {
			st.Error = c.Err.Error()
		}
		switch {
		case c.Err != nil && errors.Is(c.Err, llm.ErrNotSent):
			zero := 0.0
			st.USD = &zero
		case c.Err != nil:
		case o.Prices != nil:
			if p, err := o.Prices.Lookup(llm.ModelUsed(c.Request, c.Response)); err == nil {
				usd := p.Cost(c.Response.Usage)
				st.USD = &usd
			}
		}
		if _, err := s.AppendStep(ctx, st); err != nil && o.OnError != nil {
			o.OnError(err)
		}
	}
}
