package synth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/krishhna24/kcook/internal/repo"
)

type Patch struct {
	Diff  string   `json:"diff"`
	Files []string `json:"files"`
	Spans []Span   `json:"spans"`
}

func (p *Patch) Empty() bool { return p == nil || strings.TrimSpace(p.Diff) == "" }

func (p *Patch) UnitFor(file string, line int) (string, bool) {
	if p == nil {
		return "", false
	}
	for _, s := range p.Spans {
		if s.File == file && line >= s.Start && line <= s.End {
			return s.Unit, true
		}
	}
	return "", false
}

type Piece struct {
	Unit   Unit
	Anchor *Sibling
	Code   Code
}

func Build(root string, pieces []Piece) (*Patch, error) {
	byFile := map[string][]Piece{}
	for _, p := range pieces {
		byFile[p.Unit.File] = append(byFile[p.Unit.File], p)
	}
	files := slices.Sorted(maps.Keys(byFile))
	patch := &Patch{Files: files}
	var diffs []string
	for _, f := range files {
		if f == "" || filepath.IsAbs(f) || strings.Contains(f, "..") {
			return nil, fmt.Errorf("synth: unit file %q must be repo-relative", f)
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return nil, fmt.Errorf("synth: read %s: %w", f, err)
		}
		var ins []Insertion
		for _, p := range byFile[f] {
			x, err := planInsertions(src, p.Unit, p.Anchor, p.Code)
			if err != nil {
				return nil, fmt.Errorf("unit %s: %w", p.Unit.ID, err)
			}
			ins = append(ins, x...)
		}
		d, spans, err := UnifiedDiff(f, src, ins)
		if err != nil {
			return nil, err
		}
		diffs = append(diffs, d)
		patch.Spans = append(patch.Spans, spans...)
	}
	patch.Diff = strings.Join(diffs, "")
	return patch, nil
}

func Apply(ctx context.Context, ws repo.Workspace, pieces []Piece) (*Patch, error) {
	p, err := Build(ws.Root, pieces)
	if err != nil {
		return nil, err
	}
	if p.Empty() {
		return nil, errors.New("synth: nothing to apply")
	}
	if err := repo.Apply(ctx, ws, []byte(p.Diff)); err != nil {
		return nil, err
	}
	return p, nil
}

func Revert(ctx context.Context, ws repo.Workspace, p *Patch) error {
	if p.Empty() {
		return nil
	}
	rev, err := ReverseDiff(p.Diff)
	if err != nil {
		return err
	}
	return repo.Apply(ctx, ws, []byte(rev))
}
