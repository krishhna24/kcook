package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
)

type ScanOptions struct {
	Exclude []string
	Workers int
}

var DefaultExcludes = []string{".git", ".kcook", "build", "bld", "node_modules"}

func Scan(ctx context.Context, root string, opts ScanOptions) ([]File, error) {
	excludes := opts.Exclude
	if excludes == nil {
		excludes = DefaultExcludes
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}

	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		errOnce  sync.Once
		firstErr error
	)
	fail := func(err error) {
		errOnce.Do(func() { firstErr = err })
		cancel()
	}

	jobs := make(chan string)
	results := make(chan File)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for rel := range jobs {
				if ctx.Err() != nil {
					return
				}
				f, err := readFile(root, rel)
				if err != nil {
					fail(err)
					return
				}
				select {
				case results <- f:
				case <-ctx.Done():
					return
				}
			}
		})
	}

	wg.Go(func() {
		defer close(jobs)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && isExcluded(d.Name(), excludes) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || isExcluded(d.Name(), excludes) {
				return nil
			}
			if ext := filepath.Ext(d.Name()); ext != ".c" && ext != ".h" {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			select {
			case jobs <- filepath.ToSlash(rel):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if err != nil && ctx.Err() == nil {
			fail(fmt.Errorf("scan %s: %w", root, err))
		}
	})

	go func() {
		wg.Wait()
		close(results)
	}()

	var files []File
	for f := range results {
		files = append(files, f)
	}

	if firstErr != nil {
		return nil, firstErr
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func isExcluded(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, err := filepath.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}

func readFile(root, rel string) (File, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return File{}, fmt.Errorf("scan %s: %w", rel, err)
	}
	sum := sha256.Sum256(data)
	return File{
		Path:  rel,
		Lang:  LangC,
		Hash:  hex.EncodeToString(sum[:]),
		Bytes: len(data),
		Lines: countLines(data),
	}, nil
}

func countLines(b []byte) int {
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}
