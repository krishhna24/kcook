package characterize

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/krishhna24/kcook/internal/index"
)

type Source interface {
	Lines(file string, start, end int) (string, error)
}

type DirSource struct {
	Root string

	mu    sync.Mutex
	cache map[string][]string
}

func NewDirSource(root string) *DirSource { return &DirSource{Root: root} }

func (s *DirSource) Lines(file string, start, end int) (string, error) {
	lines, err := s.file(file)
	if err != nil {
		return "", err
	}
	if start < 1 || end < start || end > len(lines) {
		return "", fmt.Errorf("%s: lines %d-%d out of range (file has %d)", file, start, end, len(lines))
	}
	return strings.Join(lines[start-1:end], "\n"), nil
}

func (s *DirSource) file(file string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.cache[file]; ok {
		return l, nil
	}
	data, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(file)))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	l := strings.Split(text, "\n")
	if s.cache == nil {
		s.cache = map[string][]string{}
	}
	s.cache[file] = l
	return l, nil
}

func SymbolText(src Source, s index.Symbol) (string, error) {
	return src.Lines(s.File, s.StartLine, s.EndLine)
}

func EstimateTokens(s string) int { return (len(s) + 3) / 4 }

func IsHeader(path string) bool { return strings.HasSuffix(path, ".h") }
