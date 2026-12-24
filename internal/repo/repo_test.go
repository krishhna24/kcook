package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	for k, v := range map[string]string{
		"HOME":                    home,
		"XDG_CONFIG_HOME":         home,
		"GIT_CONFIG_GLOBAL":       os.DevNull,
		"GIT_CONFIG_SYSTEM":       os.DevNull,
		"GIT_CONFIG_NOSYSTEM":     "1",
		"GIT_CEILING_DIRECTORIES": filepath.Dir(home),
		"GIT_AUTHOR_NAME":         "kcook test",
		"GIT_AUTHOR_EMAIL":        "test@example.invalid",
		"GIT_COMMITTER_NAME":      "kcook test",
		"GIT_COMMITTER_EMAIL":     "test@example.invalid",
	} {
		t.Setenv(k, v)
	}
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const funcC = "int a(void) { return 1; }\nint b(void) { return 2; }\nint c(void) { return 3; }\n"

func newGitRepo(t *testing.T) string {
	t.Helper()
	isolateGit(t)
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "src", "func.c"), funcC)
	write(t, filepath.Join(dir, "README"), "minidb\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "initial")
	run(t, dir, "tag", "-a", "v1", "-m", "v1")
	root, err := canonicalPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRegister(t *testing.T) {
	root := newGitRepo(t)
	ctx := context.Background()
	head := run(t, root, "rev-parse", "HEAD")

	r, err := Register(ctx, root, "sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Root != root || r.Engine != "sqlite" || r.Ref != "HEAD" || r.Commit != head || len(r.ID) != 16 {
		t.Fatalf("repo = %+v", r)
	}
	tagged, err := Register(ctx, root, "sqlite", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if tagged.Commit != head {
		t.Fatalf("annotated tag resolved to %s, want commit %s", tagged.Commit, head)
	}
	if tagged.ID != r.ID {
		t.Fatal("ID must depend only on the root")
	}

	write(t, filepath.Join(root, "build", "sqlite3.o"), "obj")
	if _, err := Register(ctx, root, "sqlite", ""); err != nil {
		t.Fatalf("untracked file: %v", err)
	}
}

func TestRegisterErrors(t *testing.T) {
	root := newGitRepo(t)
	ctx := context.Background()

	cases := []struct {
		name      string
		root, ref string
		want      error
		setup     func()
	}{
		{name: "not a repo", root: t.TempDir(), want: ErrNotRepo},
		{name: "subdirectory", root: filepath.Join(root, "src"), want: ErrNotRepo},
		{name: "missing path", root: filepath.Join(root, "nope"), want: ErrNotRepo},
		{name: "missing ref", root: root, ref: "version-9.9.9", want: ErrMissingRef},
		{name: "flag-like ref", root: root, ref: "--all", want: ErrMissingRef},
		{
			name: "dirty tracked file", root: root, want: ErrDirtyTree,
			setup: func() { write(t, filepath.Join(root, "README"), "changed\n") },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup()
			}
			_, err := Register(ctx, tc.root, "sqlite", tc.ref)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := Register(ctx, root, "", ""); err == nil {
		t.Fatal("empty engine: want error")
	}
}

func setup(t *testing.T) (Repo, *Manager) {
	t.Helper()
	root := newGitRepo(t)
	r, err := Register(context.Background(), root, "sqlite", "v1")
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	return r, m
}

func removeAtCleanup(t *testing.T, m *Manager, ws Workspace) {
	t.Cleanup(func() {
		if err := m.Remove(context.Background(), ws, RemoveOptions{Force: true}); err != nil {
			t.Error(err)
		}
	})
}

func TestCreateAndRemove(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()

	ws, err := m.Create(ctx, r, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Branch != "kcook/s1" || ws.Base != r.Commit || ws.RepoRoot != r.Root || !strings.HasPrefix(ws.Root, m.Dir()) {
		t.Fatalf("workspace = %+v (dir %s)", ws, m.Dir())
	}
	if got := read(t, filepath.Join(ws.Root, "src", "func.c")); got != funcC {
		t.Fatalf("worktree content = %q", got)
	}
	if got := run(t, ws.Root, "rev-parse", "HEAD"); got != r.Commit {
		t.Fatalf("worktree HEAD = %s, want %s", got, r.Commit)
	}
	if b := run(t, r.Root, "branch", "--show-current"); b != "main" {
		t.Fatalf("main checkout switched to %s", b)
	}

	if _, err := m.Create(ctx, r, "s1"); !errors.Is(err, ErrWorktreeExists) {
		t.Fatalf("second create: err = %v", err)
	}

	if err := m.Remove(ctx, ws, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree dir still there: %v", err)
	}
	if branchExists(ctx, r.Root, ws.Branch) {
		t.Fatal("branch not deleted")
	}
	ws2, err := m.Create(ctx, r, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, ws2, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRefusesLeftovers(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()

	write(t, filepath.Join(m.Dir(), "stray", "file"), "x")
	if _, err := m.Create(ctx, r, "stray"); !errors.Is(err, ErrWorktreeExists) {
		t.Fatalf("stray dir: err = %v", err)
	}
	if got := read(t, filepath.Join(m.Dir(), "stray", "file")); got != "x" {
		t.Fatal("stray directory was modified")
	}

	run(t, r.Root, "branch", "kcook/old", r.Commit)
	if _, err := m.Create(ctx, r, "old"); !errors.Is(err, ErrWorktreeExists) {
		t.Fatalf("existing branch: err = %v", err)
	}
	if !branchExists(ctx, r.Root, "kcook/old") {
		t.Fatal("existing branch was deleted")
	}
}

func TestCreateValidates(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()
	for _, id := range []string{"", "a/b", "..", ".hidden", "-x", "a b", strings.Repeat("x", 65)} {
		if _, err := m.Create(ctx, r, id); !errors.Is(err, ErrInvalidSession) {
			t.Errorf("session %q: err = %v", id, err)
		}
	}
	gone := r
	gone.Commit = strings.Repeat("0", 40)
	if _, err := m.Create(ctx, gone, "s"); !errors.Is(err, ErrMissingRef) {
		t.Errorf("missing commit: err = %v", err)
	}
}

func TestCreateDoesNotRunRepoHooks(t *testing.T) {
	r, m := setup(t)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(r.Root, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\ntouch "+marker+"\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}

	ws, err := m.Create(context.Background(), r, "nohooks")
	if err != nil {
		t.Fatal(err)
	}
	removeAtCleanup(t, m, ws)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("post-checkout hook ran")
	}
}

const patchFunc = `--- a/src/func.c
+++ b/src/func.c
@@ -1,3 +1,3 @@
 int a(void) { return 1; }
-int b(void) { return 2; }
+int b(void) { return 20; }
 int c(void) { return 3; }
--- /dev/null
+++ b/src/new.c
@@ -0,0 +1 @@
+int yearweek(void) { return 0; }
`

func TestApplyAndDiff(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()
	ws, err := m.Create(ctx, r, "apply")
	if err != nil {
		t.Fatal(err)
	}

	if err := Apply(ctx, ws, []byte(patchFunc)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(ws.Root, "src", "func.c")); !strings.Contains(got, "return 20;") {
		t.Fatalf("patch not applied: %q", got)
	}
	if got := read(t, filepath.Join(r.Root, "src", "func.c")); got != funcC {
		t.Fatal("registered checkout was modified")
	}
	if _, err := os.Stat(filepath.Join(r.Root, "src", "new.c")); err == nil {
		t.Fatal("new file appeared in the registered checkout")
	}

	diff, err := Diff(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"+int b(void) { return 20; }", "+++ b/src/new.c", "+int yearweek(void)"} {
		if !strings.Contains(string(diff), want) {
			t.Errorf("diff lacks %q:\n%s", want, diff)
		}
	}
	if staged := run(t, ws.Root, "diff", "--cached", "--name-only"); strings.Contains(staged, "func.c") {
		t.Fatalf("Diff staged changes: %s", staged)
	}

	ws2, err := m.Create(ctx, r, "replay")
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, ws2, diff); err != nil {
		t.Fatalf("diff does not round-trip: %v", err)
	}
	diff2, err := Diff(ctx, ws2)
	if err != nil {
		t.Fatal(err)
	}
	if string(diff2) != string(diff) {
		t.Fatalf("round-trip diff differs:\n%s\n---\n%s", diff, diff2)
	}

	if err := m.Remove(ctx, ws, RemoveOptions{}); !errors.Is(err, ErrDirtyTree) {
		t.Fatalf("remove dirty: err = %v", err)
	}
	if _, err := os.Stat(ws.Root); err != nil {
		t.Fatal("dirty workspace was removed")
	}
	if err := m.Remove(ctx, ws, RemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, ws2, RemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
}

func TestApplyConflictIsAtomic(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()
	ws, err := m.Create(ctx, r, "conflict")
	if err != nil {
		t.Fatal(err)
	}
	removeAtCleanup(t, m, ws)

	bad := `--- a/README
+++ b/README
@@ -1 +1 @@
-minidb
+minidb v2
--- a/src/func.c
+++ b/src/func.c
@@ -1,3 +1,3 @@
 int a(void) { return 1; }
-int b(void) { return 999; }
+int b(void) { return 20; }
 int c(void) { return 3; }
`
	err = Apply(ctx, ws, []byte(bad))
	var pe *PatchConflictError
	if !errors.Is(err, ErrPatchConflict) || !errors.As(err, &pe) || !strings.Contains(pe.Detail, "src/func.c") {
		t.Fatalf("err = %v, want a conflict naming src/func.c", err)
	}
	if got := read(t, filepath.Join(ws.Root, "README")); got != "minidb\n" {
		t.Fatal("partial patch was applied")
	}

	if err := Apply(ctx, ws, []byte(patchFunc)); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, ws, []byte(patchFunc)); !errors.Is(err, ErrPatchConflict) {
		t.Fatalf("re-apply: err = %v", err)
	}

	escape := "--- a/../escape.c\n+++ b/../escape.c\n@@ -0,0 +1 @@\n+x\n"
	if err := Apply(ctx, ws, []byte(escape)); !errors.Is(err, ErrPatchConflict) {
		t.Fatalf("escape: err = %v", err)
	}
	if err := Apply(ctx, ws, []byte("  \n")); !errors.Is(err, ErrEmptyPatch) {
		t.Fatalf("empty: err = %v", err)
	}
}

func TestRemoveRefusesMovedBranch(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()
	ws, err := m.Create(ctx, r, "moved")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws.Root, "README"), "edited\n")
	run(t, ws.Root, "commit", "-q", "-am", "work")

	if err := m.Remove(ctx, ws, RemoveOptions{}); !errors.Is(err, ErrBranchMoved) {
		t.Fatalf("err = %v, want ErrBranchMoved", err)
	}
	if err := m.Remove(ctx, ws, RemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if branchExists(ctx, r.Root, ws.Branch) {
		t.Fatal("branch survived forced remove")
	}
}

func TestConcurrentSessions(t *testing.T) {
	r, m := setup(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ws, err := m.Create(ctx, r, fmt.Sprintf("c%d", i))
			if err != nil {
				errs <- err
				return
			}
			if err := Apply(ctx, ws, []byte(patchFunc)); err != nil {
				errs <- err
			}
			if _, err := Diff(ctx, ws); err != nil {
				errs <- err
			}
			if err := m.Remove(ctx, ws, RemoveOptions{Force: true}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if out := run(t, r.Root, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
		t.Fatalf("worktrees left behind:\n%s", out)
	}
}
