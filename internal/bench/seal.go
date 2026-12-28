package bench

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type SealSource struct {
	Tree    string
	History string
	Dest    string
	Mode    MaskMode
}

type SealAction struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Reason string `json:"reason"`
	Lines  []int  `json:"lines,omitempty"`
}

type SealedWorkspace struct {
	Dir       string       `json:"dir"`
	TaskID    string       `json:"task_id"`
	Base      string       `json:"base"`
	Reference string       `json:"reference"`
	Mask      *MaskResult  `json:"mask,omitempty"`
	Terms     []LeakTerm   `json:"terms"`
	Actions   []SealAction `json:"actions"`

	removedContent map[string][]byte
}

func (sw *SealedWorkspace) Removed() []string {
	var out []string
	for _, a := range sw.Actions {
		if a.Action == "remove" {
			out = append(out, a.Path)
		}
	}
	sort.Strings(out)
	return out
}

func Seal(ctx context.Context, t Task, src SealSource) (*SealedWorkspace, error) {
	if src.Dest == "" {
		return nil, errors.New("seal: no Dest")
	}
	destAbs, err := filepath.Abs(src.Dest)
	if err != nil {
		return nil, err
	}
	for _, d := range []string{src.Tree, src.History} {
		if d == "" {
			continue
		}
		if under(destAbs, d) || under(d, destAbs) {
			return nil, fmt.Errorf("seal: dest %s overlaps source %s", destAbs, d)
		}
	}
	sw := &SealedWorkspace{Dir: destAbs, TaskID: t.ID}

	var ref []byte
	refBodies := ""
	switch t.Kind {
	case KindContamination:
		if t.Pin == nil || t.Pin.PinRef == "" {
			return nil, fmt.Errorf("seal %s: contamination task has no pin_ref", t.ID)
		}
		if src.History == "" {
			return nil, fmt.Errorf("seal %s: contamination tasks are sealed at their pin and need SealSource.History", t.ID)
		}
		if _, err := ExportSnapshot(ctx, src.History, t.Pin.PinRef, destAbs); err != nil {
			return nil, err
		}
		sw.Base = t.Pin.PinRef
		refRev := t.Pin.PinRef
		if t.Pin.History != nil {
			refRev = t.Pin.History.FirstRelease
		}
		if t.Mask != nil {
			b, err := snapshotGit(ctx, src.History, "show", refRev+":"+t.Mask.File)
			if err != nil {
				return nil, fmt.Errorf("seal %s: reference: %w", t.ID, err)
			}
			ref = []byte(b + "\n")
			sw.Reference = refRev + ":" + t.Mask.File
			if refBodies, err = bodiesOf(ref, t.Mask.Callbacks); err != nil || refBodies == "" {
				d, derr := snapshotGit(ctx, src.History, "diff", "-U0", t.Pin.PinRef, refRev, "--", t.Mask.File)
				if derr != nil {
					return nil, derr
				}
				refBodies = addedLines(d)
			}
		}
	default:
		if src.Tree == "" {
			return nil, fmt.Errorf("seal %s: no SealSource.Tree", t.ID)
		}
		if isGitRepo(src.Tree) {
			if _, err := ExportSnapshot(ctx, src.Tree, "HEAD", destAbs); err != nil {
				return nil, err
			}
			if sha, err := snapshotGit(ctx, src.Tree, "rev-parse", "HEAD"); err == nil {
				sw.Base = sha
			}
		} else if err := copyTreeNoVCS(src.Tree, destAbs); err != nil {
			return nil, err
		}
		if t.Mask != nil {
			if ref, err = os.ReadFile(filepath.Join(destAbs, t.Mask.File)); err != nil {
				return nil, err
			}
			sw.Reference = "HEAD:" + t.Mask.File
			if refBodies, err = bodiesOf(ref, t.Mask.Callbacks); err != nil {
				return nil, fmt.Errorf("seal %s: %w", t.ID, err)
			}
		}
	}

	if t.Mask != nil {
		p := filepath.Join(destAbs, t.Mask.File)
		cur, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if t.Kind == KindContamination {
			for _, r := range t.Mask.Registrations {
				if len(FindRegistrations(cur, r)) > 0 {
					return nil, fmt.Errorf("seal %s: %s is already registered at the pin", t.ID, r)
				}
			}
		} else {
			res, err := Mask(*t.Mask, cur, src.Mode)
			if err != nil {
				return nil, fmt.Errorf("seal %s: %w", t.ID, err)
			}
			if b0, b1 := ppBalance(cur), ppBalance(res.Masked); b0 == 0 && b1 != 0 {
				return nil, fmt.Errorf("seal %s: masking %s leaves #if/#endif unbalanced (%+d); the mask removed a preprocessor line", t.ID, t.Mask.File, b1)
			}
			if err := os.WriteFile(p, res.Masked, 0o644); err != nil {
				return nil, err
			}
			sw.Mask = res
			sw.Actions = append(sw.Actions, SealAction{
				Path: t.Mask.File, Action: "mask",
				Reason: fmt.Sprintf("task mask (%s): %d removals", res.Mode, len(res.Removals)),
			})
		}
	}

	cls, err := classifyTree(destAbs)
	if err != nil {
		return nil, err
	}
	sw.Terms = sealTerms(t, refBodies, cls)

	if err := sw.strip(cls); err != nil {
		return nil, err
	}
	if err := checkNoGit(destAbs); err != nil {
		return nil, err
	}
	return sw, nil
}

func under(p, d string) bool {
	pa, err1 := filepath.Abs(p)
	da, err2 := filepath.Abs(d)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(da, pa)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isGitRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

var vcsNames = map[string]bool{".git": true, ".fslckout": true, "_FOSSIL_": true, ".hg": true, ".svn": true}

func copyTreeNoVCS(src, dest string) error {
	if err := ensureEmptyDir(dest); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		if vcsNames[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, fi.Mode().Perm())
		}
		return nil
	})
}
