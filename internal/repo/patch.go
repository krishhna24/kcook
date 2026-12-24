package repo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
)

type PatchConflictError struct {
	Workspace string
	Detail    string
}

func (e *PatchConflictError) Error() string {
	return fmt.Sprintf("repo: patch does not apply in %s: %s", e.Workspace, e.Detail)
}

func (e *PatchConflictError) Unwrap() error { return ErrPatchConflict }

func Apply(ctx context.Context, ws Workspace, diff []byte) error {
	if len(bytes.TrimSpace(diff)) == 0 {
		return ErrEmptyPatch
	}
	if _, err := gitRaw(ctx, ws.Root, bytes.NewReader(diff), "apply", "--check", "-"); err != nil {
		return conflict(ws, err)
	}
	if _, err := gitRaw(ctx, ws.Root, bytes.NewReader(diff), "apply", "-"); err != nil {
		return conflict(ws, err)
	}
	return nil
}

func conflict(ws Workspace, err error) error {
	var ge *GitError
	if errors.As(err, &ge) && ge.Stderr != "" {
		return &PatchConflictError{Workspace: ws.Root, Detail: strings.TrimSpace(ge.Stderr)}
	}
	return &PatchConflictError{Workspace: ws.Root, Detail: err.Error()}
}

func Diff(ctx context.Context, ws Workspace) ([]byte, error) {
	if _, err := git(ctx, ws.Root, "add", "--all", "--intent-to-add"); err != nil {
		return nil, fmt.Errorf("repo: diff: %w", err)
	}
	out, err := gitRaw(ctx, ws.Root, nil, "diff",
		"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary",
		"--src-prefix=a/", "--dst-prefix=b/",
		ws.Base, "--")
	if err != nil {
		return nil, fmt.Errorf("repo: diff: %w", err)
	}
	return out, nil
}
