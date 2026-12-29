package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/repo"
)

func PrepareTree(ctx context.Context, src, dest string, mask *bench.MaskSpec) (repo.Repo, *bench.MaskResult, error) {
	if _, err := bench.ExportSnapshot(ctx, src, "HEAD", dest); err != nil {
		return repo.Repo{}, nil, err
	}
	var mres *bench.MaskResult
	if mask != nil {
		path := filepath.Join(dest, filepath.FromSlash(mask.File))
		b, err := os.ReadFile(path)
		if err != nil {
			return repo.Repo{}, nil, err
		}
		if mres, err = bench.Mask(*mask, b, bench.MaskRemove); err != nil {
			return repo.Repo{}, nil, fmt.Errorf("agent: mask: %w", err)
		}
		if err := os.WriteFile(path, mres.Masked, 0o644); err != nil {
			return repo.Repo{}, nil, err
		}
	}
	if err := InitSnapshotRepo(ctx, dest); err != nil {
		return repo.Repo{}, nil, err
	}
	r, err := repo.Register(ctx, dest, "sqlite", "HEAD")
	return r, mres, err
}

func InitSnapshotRepo(ctx context.Context, dir string) error {
	run := func(args ...string) error {
		full := append([]string{
			"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false",
			"-c", "user.name=kcook", "-c", "user.email=kcook@localhost", "-c", "init.defaultBranch=main",
		}, args...)
		cmd := exec.CommandContext(ctx, "git", full...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s in %s: %w: %s", strings.Join(args, " "), dir, err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	if err := run("init", "-q"); err != nil {
		return err
	}
	if err := run("add", "-A"); err != nil {
		return err
	}
	return run("commit", "-q", "--no-verify", "-m", "kcook base snapshot")
}
