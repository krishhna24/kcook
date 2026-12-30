package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/krishhna24/kcook/internal/bench"
	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
)

type treeSet struct {
	o      benchOptions
	mu     sync.Mutex
	sealed map[string]*bench.SealedWorkspace
}

func (ts *treeSet) check(tasks []bench.Task) error {
	for _, t := range tasks {
		if t.Kind == bench.KindContamination && !ts.o.Sealed {
			return fmt.Errorf("%s: contamination tasks run on their pinned tree; use --sealed (and --history)", t.ID)
		}
	}
	if _, err := os.Stat(filepath.Join(ts.o.Src, "VERSION")); err != nil {
		return fmt.Errorf("--src %s is not a SQLite tree: %w", ts.o.Src, err)
	}
	return nil
}

func (ts *treeSet) root(ctx context.Context, t bench.Task) (string, bool, error) {
	if !ts.o.Sealed {
		return ts.o.Src, false, nil
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if sw, ok := ts.sealed[t.ID]; ok {
		return sw.Dir, true, nil
	}
	dest, err := filepath.Abs(filepath.Join(ts.o.Work, "sealed", t.ID))
	if err != nil {
		return "", false, err
	}
	sw, err := bench.Seal(ctx, t, bench.SealSource{Tree: ts.o.Src, History: ts.o.History, Dest: dest})
	if err != nil {
		return "", false, fmt.Errorf("seal %s: %w", t.ID, err)
	}
	ts.sealed[t.ID] = sw
	return sw.Dir, true, nil
}

func (ts *treeSet) TaskFile(ctx context.Context, t bench.Task) (bench.TaskFile, error) {
	root, masked, err := ts.root(ctx, t)
	if err != nil {
		return bench.TaskFile{}, err
	}
	mt := bench.MaskedTree{Root: root, Masked: masked}
	if masked && t.Kind == bench.KindMasked {
		mt.Pristine = ts.o.Src
	}
	return mt.TaskFile(ctx, t)
}

type charIndex struct {
	ix   *index.Index
	regs []engine.Registration
	err  error
}

type indexCharacterizer struct {
	trees *treeSet
	mu    sync.Mutex
	cache map[string]*charIndex
}

func (c *indexCharacterizer) Characterize(ctx context.Context, t bench.Task, _ bench.TaskFile) (string, error) {
	root, _, err := c.trees.root(ctx, t)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	ci, ok := c.cache[root]
	if !ok {
		ci = &charIndex{}
		ci.ix, ci.err = index.Build(ctx, root, index.Options{})
		if ci.err == nil {
			ci.regs, ci.err = sqlite.Adapter{}.Registrations(ci.ix)
		}
		c.cache[root] = ci
	}
	c.mu.Unlock()
	if ci.err != nil {
		return "", fmt.Errorf("index %s: %w", root, ci.err)
	}
	opts, err := defaultCharFlags().options()
	if err != nil {
		return "", err
	}
	rep, err := characterize.Characterize(ctx, characterize.Input{
		Request: charRequest(t), Index: ci.ix, Registrations: ci.regs, Source: characterize.NewDirSource(root),
		Options: opts,
	})
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := characterize.WriteMarkdown(&b, rep); err != nil {
		return "", err
	}
	return b.String(), nil
}

func charRequest(t bench.Task) characterize.Request {
	req := characterize.Request{
		Name: t.SQLName, Engine: "sqlite", Category: characterize.Scalar,
		Description: strings.TrimSpace(bench.Spec(t)),
	}
	if t.Category == "aggregate" {
		req.Category = characterize.Aggregate
	}
	seen := map[int]bool{}
	for _, line := range t.Registration {
		macro, args, ok := strings.Cut(line, "(")
		if !ok {
			continue
		}
		parts := strings.Split(args, ",")
		if req.Hints.Macro == "" {
			req.Hints.Macro = strings.TrimSpace(macro)
		}
		if strings.TrimSpace(parts[0]) != t.SQLName || len(parts) < 2 {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && !seen[n] {
			seen[n] = true
			req.NArgs = append(req.NArgs, n)
		}
	}
	slices.Sort(req.NArgs)
	if t.Mask != nil {
		req.Mask = slices.Sorted(slices.Values(t.Mask.Callbacks))
	}
	return req
}
