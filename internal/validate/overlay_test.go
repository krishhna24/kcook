package validate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOverlayApplyPatchLeavesBaseAlone(t *testing.T) {
	if _, err := exec.LookPath("patch"); err != nil {
		t.Skip("patch not installed")
	}
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "src", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"src/a.c": "one\ntwo\nthree\n", "src/b.c": "untouched\n", "README": "hi\n"} {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(name)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	o, err := NewOverlay(base, filepath.Join(t.TempDir(), "tree"))
	if err != nil {
		t.Fatal(err)
	}
	diff := []byte(`--- a/src/a.c
+++ b/src/a.c
@@ -1,3 +1,3 @@
 one
-two
+TWO
 three
--- /dev/null
+++ b/src/deep/new.c
@@ -0,0 +1 @@
+new file
`)
	files, err := o.ApplyPatch(context.Background(), NewRunner(), diff)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0] != "src/a.c" || files[1] != "src/deep/new.c" {
		t.Errorf("files = %q", files)
	}
	read := func(root, rel string) string { b, _ := os.ReadFile(filepath.Join(root, rel)); return string(b) }
	if got := read(o.Dir, "src/a.c"); got != "one\nTWO\nthree\n" {
		t.Errorf("overlay a.c = %q", got)
	}
	if got := read(o.Dir, "src/deep/new.c"); got != "new file\n" {
		t.Errorf("overlay new.c = %q", got)
	}
	if got := read(base, "src/a.c"); got != "one\ntwo\nthree\n" {
		t.Errorf("base was modified: %q", got)
	}
	if _, err := os.Stat(filepath.Join(base, "src", "deep", "new.c")); err == nil {
		t.Error("new file leaked into base")
	}
	if read(o.Dir, "src/b.c") != "untouched\n" || read(o.Dir, "README") != "hi\n" {
		t.Error("untouched files must stay visible through links")
	}
	if !o.Changed("src/a.c") || o.Changed("src/b.c") {
		t.Error("Changed")
	}
}

func TestDiffFilesRejectsUnsafePaths(t *testing.T) {
	for _, header := range []string{"+++ b/../etc/passwd", "+++ /etc/passwd", "+++ b//abs"} {
		if _, err := DiffFiles([]byte("--- a/x\n" + header + "\n")); err == nil {
			t.Errorf("%q accepted", header)
		}
	}
	got, err := DiffFiles([]byte("--- a/src/func.c\t2026-01-01\n+++ b/src/func.c\t2026-01-02\n"))
	if err != nil || len(got) != 1 || got[0] != "src/func.c" {
		t.Errorf("timestamps: %q %v", got, err)
	}
}
