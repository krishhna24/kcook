package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func ExportSnapshot(ctx context.Context, repoDir, commit, dest string) (string, error) {
	repoAbs, err := filepath.Abs(repoDir)
	if err != nil {
		return "", err
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(repoAbs, destAbs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("snapshot: dest %s is inside the repository %s", destAbs, repoAbs)
	}
	sha, err := snapshotGit(ctx, repoAbs, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("snapshot: resolve %q: %w", commit, err)
	}
	if err := ensureEmptyDir(destAbs); err != nil {
		return "", err
	}

	archive := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "archive", "--format=tar", sha)
	archive.Dir = repoAbs
	archive.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	untar := exec.CommandContext(ctx, "tar", "-x", "--no-same-owner", "-f", "-", "-C", destAbs)
	untar.Env = append(os.Environ(), "LC_ALL=C")
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return "", err
	}
	untar.Stdin = pipe
	var archErr, tarErr bytes.Buffer
	archive.Stderr, untar.Stderr = &archErr, &tarErr
	if err := untar.Start(); err != nil {
		return "", fmt.Errorf("snapshot: start tar: %w", err)
	}
	if err := archive.Run(); err != nil {
		_ = untar.Wait()
		return "", fmt.Errorf("snapshot: git archive %s: %w: %s", sha, err, strings.TrimSpace(archErr.String()))
	}
	if err := untar.Wait(); err != nil {
		return "", fmt.Errorf("snapshot: tar -x: %w: %s", err, strings.TrimSpace(tarErr.String()))
	}

	if err := checkNoGit(destAbs); err != nil {
		return "", err
	}
	return destAbs, nil
}

func ensureEmptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(dir, 0o755)
	case err != nil:
		return err
	case len(entries) > 0:
		return fmt.Errorf("snapshot: dest %s is not empty", dir)
	}
	return nil
}

func checkNoGit(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			return fmt.Errorf("snapshot: %s exists in the exported tree", p)
		}
		return nil
	})
}

func snapshotGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}
