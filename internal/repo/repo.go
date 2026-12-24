package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var (
	ErrNotRepo        = errors.New("repo: not the top level of a git repository")
	ErrDirtyTree      = errors.New("repo: working tree has uncommitted changes")
	ErrMissingRef     = errors.New("repo: ref not found")
	ErrWorktreeExists = errors.New("repo: worktree already exists")
	ErrBranchMoved    = errors.New("repo: session branch has moved past its base commit")
	ErrPatchConflict  = errors.New("repo: patch does not apply")
	ErrEmptyPatch     = errors.New("repo: empty patch")
	ErrInvalidSession = errors.New("repo: invalid session ID")
)

type Repo struct {
	ID     string `json:"id"`
	Root   string `json:"root"`
	Engine string `json:"engine"`
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}

func repoID(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:8])
}

func Register(ctx context.Context, root, engine, ref string) (Repo, error) {
	if engine == "" {
		return Repo{}, errors.New("repo: engine name is required")
	}
	if ref == "" {
		ref = "HEAD"
	}
	abs, err := canonicalPath(root)
	if err != nil {
		return Repo{}, fmt.Errorf("%w: %s: %w", ErrNotRepo, root, err)
	}
	top, err := git(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return Repo{}, fmt.Errorf("%w: %s: %w", ErrNotRepo, abs, err)
	}
	if top, err = canonicalPath(top); err != nil || top != abs {
		return Repo{}, fmt.Errorf("%w: %s is inside the repository at %s", ErrNotRepo, abs, top)
	}

	commit, err := resolveCommit(ctx, abs, ref)
	if err != nil {
		return Repo{}, err
	}
	if err := checkClean(ctx, abs, false); err != nil {
		return Repo{}, err
	}
	return Repo{ID: repoID(abs), Root: abs, Engine: engine, Ref: ref, Commit: commit}, nil
}

func resolveCommit(ctx context.Context, dir, ref string) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("%w: %q", ErrMissingRef, ref)
	}
	out, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil || out == "" {
		return "", fmt.Errorf("%w: %q in %s", ErrMissingRef, ref, dir)
	}
	return out, nil
}

func checkClean(ctx context.Context, dir string, withUntracked bool) error {
	untracked := "--untracked-files=no"
	if withUntracked {
		untracked = "--untracked-files=all"
	}
	out, err := git(ctx, dir, "status", "--porcelain", untracked)
	if err != nil {
		return err
	}
	if out == "" {
		return nil
	}
	lines := strings.Split(out, "\n")
	shown := lines[:min(len(lines), 5)]
	more := ""
	if len(lines) > len(shown) {
		more = fmt.Sprintf(" (and %d more)", len(lines)-len(shown))
	}
	return fmt.Errorf("%w in %s: %s%s", ErrDirtyTree, dir, strings.Join(shown, "; "), more)
}

func canonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
