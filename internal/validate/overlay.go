package validate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

type Overlay struct {
	Base string
	Dir  string
}

func NewOverlay(base, dir string) (*Overlay, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := linkEntries(base, dir); err != nil {
		return nil, err
	}
	return &Overlay{Base: base, Dir: dir}, nil
}

func linkEntries(from, to string) error {
	ents, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if e.Name() == ".git" {
			continue
		}
		if err := os.Symlink(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (o *Overlay) Materialize(rel string) error {
	if err := checkRel(rel); err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	cur, base := o.Dir, o.Base
	for i, p := range parts {
		cur, base = filepath.Join(cur, p), filepath.Join(base, p)
		fi, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if i < len(parts)-1 {
				if err := os.Mkdir(cur, 0o755); err != nil {
					return err
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if err := os.Remove(cur); err != nil {
			return err
		}
		if i < len(parts)-1 {
			if err := os.Mkdir(cur, 0o755); err != nil {
				return err
			}
			if err := linkEntries(base, cur); err != nil {
				return err
			}
		} else if err := copyFile(base, cur); err != nil {
			return err
		}
	}
	return nil
}

func (o *Overlay) WriteFile(rel string, data []byte) error {
	if err := o.Materialize(rel); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(o.Dir, filepath.FromSlash(rel)), data, 0o644)
}

func (o *Overlay) ApplyPatch(ctx context.Context, r *Runner, diff []byte) ([]string, error) {
	diff = Recount(diff)
	files, err := DiffFiles(diff)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := o.Materialize(f); err != nil {
			return nil, fmt.Errorf("materialize %s: %w", f, err)
		}
	}
	res := r.Bind([]string{o.Base}, []string{o.Dir}).Run(ctx, engine.Command{
		Name:    "patch",
		Argv:    []string{"patch", "-p1", "--batch", "--forward", "--no-backup-if-mismatch", "-d", o.Dir},
		Dir:     o.Dir,
		Stdin:   string(diff),
		Timeout: time.Minute,
	})
	if !res.OK() {
		if res.Err != nil {
			return nil, fmt.Errorf("patch: %w", res.Err)
		}
		return nil, fmt.Errorf("patch failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Output()))
	}
	return files, nil
}

func DiffFiles(diff []byte) ([]string, error) {
	var files []string
	seen := map[string]bool{}
	var minus string
	for line := range strings.SplitSeq(string(diff), "\n") {
		switch {
		case strings.HasPrefix(line, "--- "):
			minus = headerPath(line[4:])
		case strings.HasPrefix(line, "+++ "):
			p := headerPath(line[4:])
			if p == "/dev/null" {
				p = minus
			}
			rel, err := stripOne(p)
			if err != nil {
				return nil, err
			}
			if !seen[rel] {
				seen[rel] = true
				files = append(files, rel)
			}
		}
	}
	if len(files) == 0 {
		return nil, errors.New("no file headers found in diff")
	}
	return files, nil
}

func headerPath(s string) string {
	if i := strings.IndexByte(s, '\t'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func stripOne(p string) (string, error) {
	if path.IsAbs(p) {
		return "", fmt.Errorf("absolute diff path %q", p)
	}
	_, after, ok := strings.Cut(p, "/")
	if !ok {
		return "", fmt.Errorf("diff path %q has no leading component to strip", p)
	}
	return after, checkRel(after)
}

func checkRel(rel string) error {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.HasPrefix(rel, "../") || rel == ".." {
		return fmt.Errorf("unsafe path %q", rel)
	}
	return nil
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return errors.Join(err, out.Close())
}

func (o *Overlay) Changed(rel string) bool {
	a, err1 := os.ReadFile(filepath.Join(o.Base, filepath.FromSlash(rel)))
	b, err2 := os.ReadFile(filepath.Join(o.Dir, filepath.FromSlash(rel)))
	return err1 != nil || err2 != nil || !bytes.Equal(a, b)
}
