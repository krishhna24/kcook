package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

const BranchPrefix = "kcook/"

type Workspace struct {
	Root      string `json:"root"`
	Branch    string `json:"branch"`
	SessionID string `json:"session_id"`
	RepoRoot  string `json:"repo_root"`
	Base      string `json:"base"`
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type Manager struct {
	dir string
	mu  sync.Mutex
}

func NewManager(dir string) (*Manager, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &Manager{dir: abs}, nil
}

func (m *Manager) Dir() string { return m.dir }

func (m *Manager) Create(ctx context.Context, r Repo, sessionID string) (Workspace, error) {
	if !sessionIDPattern.MatchString(sessionID) {
		return Workspace{}, fmt.Errorf("%w: %q (use 1-64 letters, digits, '-' or '_')", ErrInvalidSession, sessionID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	ws := Workspace{
		Root:      filepath.Join(m.dir, sessionID),
		Branch:    BranchPrefix + sessionID,
		SessionID: sessionID,
		RepoRoot:  r.Root,
		Base:      r.Commit,
	}
	switch _, err := os.Lstat(ws.Root); {
	case err == nil:
		return Workspace{}, fmt.Errorf("%w: directory %s", ErrWorktreeExists, ws.Root)
	case !errors.Is(err, os.ErrNotExist):
		return Workspace{}, err
	}
	if branchExists(ctx, r.Root, ws.Branch) {
		return Workspace{}, fmt.Errorf("%w: branch %s in %s", ErrWorktreeExists, ws.Branch, r.Root)
	}
	if _, err := resolveCommit(ctx, r.Root, r.Commit); err != nil {
		return Workspace{}, err
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return Workspace{}, err
	}
	if _, err := git(ctx, r.Root, "worktree", "add", "--no-track", "-b", ws.Branch, ws.Root, r.Commit); err != nil {
		return Workspace{}, fmt.Errorf("repo: create worktree: %w", err)
	}
	if p, err := canonicalPath(ws.Root); err == nil {
		ws.Root = p
	}
	return ws, nil
}

type RemoveOptions struct {
	Force bool
}

func (m *Manager) Remove(ctx context.Context, ws Workspace, opts RemoveOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !opts.Force {
		if err := checkClean(ctx, ws.Root, true); err != nil {
			return err
		}
		tip, err := git(ctx, ws.RepoRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+ws.Branch)
		if err == nil && tip != ws.Base {
			return fmt.Errorf("%w: %s is at %s, base %s", ErrBranchMoved, ws.Branch, tip, ws.Base)
		}
	}
	args := []string{"worktree", "remove"}
	if opts.Force {
		args = append(args, "--force")
	}
	if _, err := git(ctx, ws.RepoRoot, append(args, ws.Root)...); err != nil {
		return fmt.Errorf("repo: remove worktree: %w", err)
	}
	if branchExists(ctx, ws.RepoRoot, ws.Branch) {
		if _, err := git(ctx, ws.RepoRoot, "branch", "-D", ws.Branch); err != nil {
			return fmt.Errorf("repo: delete branch: %w", err)
		}
	}
	return nil
}

func branchExists(ctx context.Context, dir, branch string) bool {
	_, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}
