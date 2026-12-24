package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

var schema = []string{indexSchema, sessionsSchema}

const indexSchema = `
CREATE TABLE repos (
  id      INTEGER PRIMARY KEY,
  root    TEXT NOT NULL UNIQUE,
  engine  TEXT NOT NULL,
  indexed_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE files (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  path TEXT NOT NULL, lang TEXT NOT NULL, hash TEXT NOT NULL,
  bytes INTEGER NOT NULL, lines INTEGER NOT NULL, parse_errors INTEGER NOT NULL,
  PRIMARY KEY (repo_id, path)
);
CREATE TABLE symbols (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  id TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, file TEXT NOT NULL,
  start_line INTEGER NOT NULL, end_line INTEGER NOT NULL, name_offset INTEGER NOT NULL, static INTEGER NOT NULL,
  signature TEXT NOT NULL, guards TEXT NOT NULL,
  PRIMARY KEY (repo_id, id)
);
CREATE INDEX symbols_name ON symbols(repo_id, name);
CREATE TABLE edges (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  src TEXT NOT NULL, dst TEXT NOT NULL, kind TEXT NOT NULL,
  PRIMARY KEY (repo_id, src, dst, kind)
);
CREATE TABLE registrations (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  sql_name TEXT NOT NULL, macro TEXT NOT NULL, tbl TEXT NOT NULL,
  file TEXT NOT NULL, line INTEGER NOT NULL,
  data TEXT NOT NULL,
  PRIMARY KEY (repo_id, file, line)
);
CREATE INDEX registrations_name ON registrations(repo_id, sql_name);
`

type Store struct {
	db *sql.DB

	memMu    sync.Mutex
	memReady bool
}

func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func rollback(tx *sql.Tx) { _ = tx.Rollback() }

type scanner interface{ Scan(dest ...any) error }

func queryAll[T any](ctx context.Context, db *sql.DB, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for ; v < len(schema); v++ {
		if err := s.applySchema(ctx, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applySchema(ctx context.Context, v int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, schema[v]); err != nil {
		return fmt.Errorf("schema v%d: %w", v+1, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SaveIndex(ctx context.Context, engineName string, ix *index.Index, regs []engine.Registration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)

	if _, err := tx.ExecContext(ctx, `DELETE FROM repos WHERE root = ?`, ix.Root); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO repos(root, engine) VALUES(?, ?)`, ix.Root, engineName)
	if err != nil {
		return err
	}
	repo, err := res.LastInsertId()
	if err != nil {
		return err
	}

	insert := func(query string, rows func(stmt *sql.Stmt) error) error {
		stmt, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return err
		}
		return errors.Join(rows(stmt), stmt.Close())
	}
	if err := insert(`INSERT INTO files VALUES(?,?,?,?,?,?,?)`, func(st *sql.Stmt) error {
		for _, f := range ix.Files {
			if _, err := st.ExecContext(ctx, repo, f.Path, f.Lang, f.Hash, f.Bytes, f.Lines, ix.ParseErrors[f.Path]); err != nil {
				return fmt.Errorf("file %s: %w", f.Path, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := insert(`INSERT INTO symbols VALUES(?,?,?,?,?,?,?,?,?,?,?)`, func(st *sql.Stmt) error {
		for _, y := range ix.Symbols {
			g, _ := json.Marshal(y.Guards)
			if _, err := st.ExecContext(ctx, repo, y.ID, y.Name, y.Kind, y.File, y.StartLine, y.EndLine, y.NameOffset, y.Static, y.Signature, string(g)); err != nil {
				return fmt.Errorf("symbol %s (%s:%d): %w", y.Name, y.File, y.StartLine, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := insert(`INSERT OR IGNORE INTO edges VALUES(?,?,?,?)`, func(st *sql.Stmt) error {
		for _, e := range ix.Edges {
			if _, err := st.ExecContext(ctx, repo, e.From, e.To, e.Kind); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := insert(`INSERT INTO registrations VALUES(?,?,?,?,?,?,?)`, func(st *sql.Stmt) error {
		for _, r := range regs {
			data, _ := json.Marshal(r)
			if _, err := st.ExecContext(ctx, repo, r.SQLName, r.Macro, r.Table, r.File, r.Line, string(data)); err != nil {
				return fmt.Errorf("registration %s (%s:%d): %w", r.SQLName, r.File, r.Line, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return tx.Commit()
}

type Loaded struct {
	Engine        string
	Index         *index.Index
	Registrations []engine.Registration
}

func (s *Store) LoadIndex(ctx context.Context, root string) (*Loaded, error) {
	var repo int64
	var eng string
	q := `SELECT id, root, engine FROM repos ORDER BY indexed_at DESC, id DESC LIMIT 1`
	var args []any
	if root != "" {
		q, args = `SELECT id, root, engine FROM repos WHERE root = ?`, []any{root}
	}
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&repo, &root, &eng); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("nothing indexed yet: run `kcook index <repo>` first")
		}
		return nil, err
	}

	parseErrs := map[string]int{}
	scanFile := func(row scanner) (index.File, error) {
		var f index.File
		var pe int
		if err := row.Scan(&f.Path, &f.Lang, &f.Hash, &f.Bytes, &f.Lines, &pe); err != nil {
			return f, err
		}
		parseErrs[f.Path] = pe
		return f, nil
	}
	files, err := queryAll(ctx, s.db, scanFile, `SELECT path, lang, hash, bytes, lines, parse_errors FROM files WHERE repo_id=? ORDER BY path`, repo)
	if err != nil {
		return nil, err
	}
	scanSymbol := func(row scanner) (index.Symbol, error) {
		var y index.Symbol
		var g string
		if err := row.Scan(&y.ID, &y.Name, &y.Kind, &y.File, &y.StartLine, &y.EndLine, &y.NameOffset, &y.Static, &y.Signature, &g); err != nil {
			return y, err
		}
		_ = json.Unmarshal([]byte(g), &y.Guards)
		return y, nil
	}
	syms, err := queryAll(ctx, s.db, scanSymbol, `SELECT id, name, kind, file, start_line, end_line, name_offset, static, signature, guards
		FROM symbols WHERE repo_id=? ORDER BY file, start_line, kind`, repo)
	if err != nil {
		return nil, err
	}
	scanEdge := func(row scanner) (index.Edge, error) {
		var e index.Edge
		err := row.Scan(&e.From, &e.To, &e.Kind)
		return e, err
	}
	edges, err := queryAll(ctx, s.db, scanEdge, `SELECT src, dst, kind FROM edges WHERE repo_id=?`, repo)
	if err != nil {
		return nil, err
	}
	scanRegistration := func(row scanner) (engine.Registration, error) {
		var data string
		var r engine.Registration
		if err := row.Scan(&data); err != nil {
			return r, err
		}
		return r, json.Unmarshal([]byte(data), &r)
	}
	regs, err := queryAll(ctx, s.db, scanRegistration, `SELECT data FROM registrations WHERE repo_id=? ORDER BY file, line`, repo)
	if err != nil {
		return nil, err
	}
	return &Loaded{Engine: eng, Index: index.NewFromParts(root, files, syms, edges, parseErrs), Registrations: regs}, nil
}
