package bench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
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

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := snapshotGit(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExportSnapshot(t *testing.T) {
	isolateGit(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeT(t, filepath.Join(repo, "src/func.c"), "int a(void) { return 1; }\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "one")
	first := gitT(t, repo, "rev-parse", "HEAD")
	writeT(t, filepath.Join(repo, "src/func.c"), "int a(void) { return 1; }\nint newFunc(void) { return 2; }\n")
	writeT(t, filepath.Join(repo, "test/new.test"), "newFunc\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "two")
	writeT(t, filepath.Join(repo, "untracked.txt"), "x\n")

	ctx := context.Background()
	dest := filepath.Join(t.TempDir(), "snap")
	got, err := ExportSnapshot(ctx, repo, first, dest)
	if err != nil {
		t.Fatal(err)
	}
	if got != dest {
		t.Errorf("path %s, want %s", got, dest)
	}
	b, err := os.ReadFile(filepath.Join(dest, "src/func.c"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "newFunc") {
		t.Error("snapshot of the first commit has the second commit's code")
	}
	for _, p := range []string{".git", "test/new.test", "untracked.txt"} {
		if _, err := os.Stat(filepath.Join(dest, p)); !os.IsNotExist(err) {
			t.Errorf("%s exists in snapshot (err=%v)", p, err)
		}
	}
	if out, err := snapshotGit(ctx, dest, "rev-parse", "--git-dir"); err == nil {
		t.Errorf("git found a repository in the snapshot: %s", out)
	}

	dest2 := t.TempDir()
	if _, err := ExportSnapshot(ctx, repo, "main", dest2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest2, "test/new.test")); err != nil {
		t.Error(err)
	}

	if _, err := ExportSnapshot(ctx, repo, first, dest2); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("non-empty dest: err=%v", err)
	}
	if _, err := ExportSnapshot(ctx, repo, first, filepath.Join(repo, "snap")); err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Errorf("dest inside repo: err=%v", err)
	}
	bogus := filepath.Join(t.TempDir(), "bogus")
	if _, err := ExportSnapshot(ctx, repo, "no-such-ref", bogus); err == nil {
		t.Error("bad ref accepted")
	}
	if _, err := os.Stat(bogus); !os.IsNotExist(err) {
		t.Error("bad ref created the destination")
	}
	if _, err := ExportSnapshot(ctx, repo, "--output=/tmp/x", filepath.Join(t.TempDir(), "o")); err == nil {
		t.Error("option-like ref accepted")
	}
}

func TestCheckNoGit(t *testing.T) {
	d := t.TempDir()
	writeT(t, filepath.Join(d, "a/b/.git"), "gitdir: elsewhere\n")
	if err := checkNoGit(d); err == nil {
		t.Error("nested .git file not reported")
	}
}

func TestPinHistoriesValid(t *testing.T) {
	for _, tk := range loadAll(t)["contamination"].Tasks {
		if tk.Pin.History == nil {
			if tk.Pin.PinRefVerified {
				t.Errorf("%s: pin_ref_verified without history", tk.ID)
			}
			continue
		}
		if err := tk.Pin.History.Validate(tk.Pin); err != nil {
			t.Errorf("%s: %v", tk.ID, err)
		}
	}
}

func TestPinsAgainstHistory(t *testing.T) {
	hist := os.Getenv("KCOOK_SQLITE_HISTORY")
	if hist == "" {
		t.Skip("KCOOK_SQLITE_HISTORY not set")
	}
	ctx := context.Background()
	if out, _ := snapshotGit(ctx, hist, "rev-parse", "--is-shallow-repository"); out != "false" {
		t.Fatalf("%s is shallow or not a repository (%q)", hist, out)
	}
	for _, tk := range loadAll(t)["contamination"].Tasks {
		h := tk.Pin.History
		if h == nil {
			t.Errorf("%s: no history", tk.ID)
			continue
		}
		t.Run(tk.ID, func(t *testing.T) {
			if _, err := snapshotGit(ctx, hist, "merge-base", "--is-ancestor", h.Added.Commit, h.Pin.Commit); err == nil {
				t.Errorf("pin %s descends from the adding commit", h.Pin.Commit)
			}
			if _, err := snapshotGit(ctx, hist, "merge-base", "--is-ancestor", h.Added.Commit, h.ReachedTrunk.Commit); err != nil {
				t.Errorf("reached_trunk does not contain the adding commit: %v", err)
			}
			tags := strings.Fields(gitT(t, hist, "tag", "--contains", h.Added.Commit, "--list", "version-*"))
			if first := lowestVersion(tags); first != h.FirstRelease {
				t.Errorf("first release containing %s is %s, recorded %s", h.Added.Commit, first, h.FirstRelease)
			}
			for _, c := range []struct {
				ref     string
				present bool
			}{{h.Pin.Commit, false}, {h.Added.Commit, true}, {h.FirstRelease, true}} {
				dir, err := ExportSnapshot(ctx, hist, c.ref, filepath.Join(t.TempDir(), "tree"))
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range h.Probes {
					b, err := os.ReadFile(filepath.Join(dir, p.File))
					if err != nil {
						t.Fatal(err)
					}
					if got := strings.Contains(string(b), p.Text); got != c.present {
						t.Errorf("%s: %q in %s: present=%v, want %v", c.ref, p.Text, p.File, got, c.present)
					}
				}
			}
		})
	}
}

func lowestVersion(tags []string) string {
	best, bestN := "", []int(nil)
	for _, tag := range tags {
		var n []int
		for f := range strings.SplitSeq(strings.TrimPrefix(tag, "version-"), ".") {
			v := 0
			for _, r := range f {
				if r < '0' || r > '9' {
					v = -1
					break
				}
				v = v*10 + int(r-'0')
			}
			if v < 0 {
				n = nil
				break
			}
			n = append(n, v)
		}
		if n == nil {
			continue
		}
		if best == "" || lessInts(n, bestN) {
			best, bestN = tag, n
		}
	}
	return best
}

func lessInts(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}
