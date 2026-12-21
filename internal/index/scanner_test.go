package index

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureRoot = "../../testdata/fixtures/minidb"

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanFixture(t *testing.T) {
	for _, workers := range []int{1, 4, 0} {
		files, err := Scan(context.Background(), fixtureRoot, ScanOptions{Workers: workers})
		if err != nil {
			t.Fatalf("workers=%d: %v", workers, err)
		}
		want := []string{"src/date.c", "src/func.c", "src/minidb.h", "src/util.c"}
		if len(files) != len(want) {
			t.Fatalf("workers=%d: got %d files %v, want %v", workers, len(files), files, want)
		}
		for i, f := range files {
			if f.Path != want[i] {
				t.Errorf("workers=%d: files[%d].Path = %q, want %q", workers, i, f.Path, want[i])
			}
			src, _ := os.ReadFile(filepath.Join(fixtureRoot, f.Path))
			sum := sha256.Sum256(src)
			if f.Hash != hex.EncodeToString(sum[:]) || f.Bytes != len(src) || f.Lang != LangC {
				t.Errorf("%s: wrong Hash/Bytes/Lang: %+v", f.Path, f)
			}
		}
	}
}

func TestScanLineCounting(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		body  string
		lines int
	}{
		"empty.c": {"", 0}, "one.c": {"int x;", 1}, "nl.c": {"int x;\n", 1}, "two.h": {"a\nb", 2},
	}
	for name, c := range cases {
		writeFile(t, filepath.Join(dir, name), c.body)
	}
	files, err := Scan(context.Background(), dir, ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if want := cases[f.Path].lines; f.Lines != want {
			t.Errorf("%s: Lines = %d, want %d", f.Path, f.Lines, want)
		}
	}
}

func TestScanCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, fixtureRoot, ScanOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestScanReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files with mode 0")
	}
	dir := t.TempDir()
	for i := range 50 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("f%02d.c", i)), "int x;\n")
	}
	bad := filepath.Join(dir, "f25.c")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	for _, workers := range []int{1, 8} {
		_, err := Scan(context.Background(), dir, ScanOptions{Workers: workers})
		if err == nil || !strings.Contains(err.Error(), "f25.c") || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("workers=%d: err = %v, want a wrapped permission error naming f25.c", workers, err)
		}
	}
}

func TestScanExcludes(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.c", "src/build/x.c", "src/b.h", "skip_me.c", "notes.txt"} {
		writeFile(t, filepath.Join(dir, p), "x")
	}
	files, err := Scan(context.Background(), dir, ScanOptions{Exclude: []string{"build", "skip_*"}, Workers: 3})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	if want := "a.c src/b.h"; strings.Join(got, " ") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}
