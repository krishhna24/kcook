package clangref

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultClang = "/home/linuxbrew/.linuxbrew/bin/clang"

type Options struct {
	Src      string
	CacheDir string
	Clang    string

	ConfigureArgs   []string
	SyntaxFlagsOnly bool
	ExtraFlags      []string
	ExtraTUs        []string
	Inactive        bool
	NoCache         bool
	Log             io.Writer
}

func (o *Options) logf(format string, a ...any) {
	if o.Log != nil {
		_, _ = fmt.Fprintf(o.Log, "clangref: "+format+"\n", a...)
	}
}

func clangPath(o Options) string {
	if o.Clang != "" {
		return o.Clang
	}
	if c := os.Getenv("KCOOK_CLANG"); c != "" {
		return c
	}
	if p, err := exec.LookPath("clang"); err == nil {
		return p
	}
	return DefaultClang
}

func ClangVersion(clang string) (string, error) {
	out, err := exec.Command(clang, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("clangref: %s --version: %w", clang, err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), nil
}

func Build(ctx context.Context, opt Options) (*Graph, error) {
	if opt.Src == "" {
		return nil, errors.New("clangref: Options.Src is empty")
	}
	src, err := filepath.Abs(opt.Src)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(src, "tool", "mksqlite3c.tcl")); err != nil {
		return nil, fmt.Errorf("clangref: %s is not a SQLite tree: %w", src, err)
	}
	if opt.CacheDir == "" {
		opt.CacheDir = filepath.Join(".kcook", "clangref")
	}
	cache, err := filepath.Abs(opt.CacheDir)
	if err != nil {
		return nil, err
	}
	if within(cache, src) {
		return nil, fmt.Errorf("clangref: cache dir %s is inside the source tree", cache)
	}
	if opt.ConfigureArgs == nil {
		opt.ConfigureArgs = []string{"--dev"}
	}
	clang := clangPath(opt)
	ver, err := ClangVersion(clang)
	if err != nil {
		return nil, err
	}
	treeHash, err := TreeHash(src)
	if err != nil {
		return nil, err
	}
	cfgArgs := append(slices.Clone(opt.ConfigureArgs), "--linemacros")
	key := hashStrings(strconv.Itoa(schemaVersion), treeHash, ver, strings.Join(cfgArgs, " "),
		strconv.FormatBool(opt.SyntaxFlagsOnly), strings.Join(opt.ExtraFlags, " "),
		strings.Join(opt.ExtraTUs, " "), strconv.FormatBool(opt.Inactive))
	cachePath := filepath.Join(cache, "graph-"+key[:24]+".gob.gz")
	if !opt.NoCache {
		t := time.Now()
		if g, err := Load(cachePath); err == nil {
			g.Stats.FromCache = true
			g.Stats.CacheLoadTime = time.Since(t)
			opt.logf("cache hit %s (%v)", cachePath, g.Stats.CacheLoadTime)
			return g, nil
		}
	}

	buildDir := filepath.Join(cache, "build-"+treeHash[:16]+"-"+hashStrings(cfgArgs...)[:8])
	gen, err := ensureAmalgamation(ctx, src, buildDir, cfgArgs, &opt)
	if err != nil {
		return nil, err
	}
	flags, err := BuildFlags(filepath.Join(buildDir, "Makefile"), opt.SyntaxFlagsOnly)
	if err != nil {
		return nil, err
	}
	flags = append(flags, opt.ExtraFlags...)
	args := append([]string{"-I" + buildDir}, flags...)

	g := &Graph{Schema: schemaVersion, Src: src, Clang: ver, Flags: flags}
	g.Stats.Generate = gen
	mapper := newAmalgMapper(src, buildDir)

	var (
		wg       sync.WaitGroup
		inactive map[string][]Range
		inErr    error
	)
	if opt.Inactive {
		wg.Go(func() {
			t := time.Now()
			inactive, inErr = inactiveRanges(ctx, clang, buildDir, "sqlite3.c", args, src, mapper.Map)
			g.Stats.Inactive = time.Since(t)
		})
	}
	t := time.Now()
	tus := []TU{{Clang: clang, Dir: buildDir, File: "sqlite3.c", Args: args, Label: "sqlite3.c", Root: src, Map: mapper.Map}}
	for _, f := range opt.ExtraTUs {
		tus = append(tus, TU{
			Clang: clang, Dir: src, File: filepath.Join(src, filepath.FromSlash(f)),
			Args: append([]string{"-I" + filepath.Join(src, "src")}, args...), Label: f, Root: src,
			Map: dirMapper(src, src),
		})
	}
	var results []*tuResult
	for _, tu := range tus {
		opt.logf("extracting %s", tu.Label)
		r, err := extractTU(ctx, tu)
		if err != nil {
			return nil, err
		}
		results = append(results, r)
		g.TUs = append(g.TUs, tu.Label)
	}
	g.Stats.Clang = time.Since(t)
	wg.Wait()
	if inErr != nil {
		return nil, inErr
	}
	g.Inactive = inactive
	merge(g, results)
	g.computeStats()
	g.index()
	opt.logf("%d functions, %d edges, %d MB of AST in %v", g.Stats.Functions, g.Stats.Edges, g.Stats.ASTBytes>>20, g.Stats.Clang)
	if !opt.NoCache {
		if err := g.Save(cachePath); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func Extract(ctx context.Context, clang, root string, files []string, args []string) (*Graph, error) {
	if clang == "" {
		clang = clangPath(Options{})
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	ver, err := ClangVersion(clang)
	if err != nil {
		return nil, err
	}
	g := &Graph{Schema: schemaVersion, Src: root, Clang: ver, Flags: args}
	var results []*tuResult
	for _, f := range files {
		r, err := extractTU(ctx, TU{Clang: clang, Dir: root, File: filepath.FromSlash(f), Args: args, Label: f, Root: root})
		if err != nil {
			return nil, err
		}
		results = append(results, r)
		g.TUs = append(g.TUs, f)
	}
	merge(g, results)
	g.computeStats()
	g.index()
	return g, nil
}

func merge(g *Graph, results []*tuResult) {
	byKey := map[string]int{}
	type ek struct {
		from, to int
		class    Class
	}
	edges := map[ek]int{}
	for _, r := range results {
		g.Stats.ASTBytes += r.astBytes
		remap := make([]int, len(r.syms))
		for i, s := range r.syms {
			k := string(s.Kind) + "\x00" + s.Key()
			if s.File == "" {
				k += "\x00" + s.TU
			}
			if j, ok := byKey[k]; ok {
				if s.Defined && !g.Symbols[j].Defined {
					g.Symbols[j] = s
				}
				remap[i] = j
				continue
			}
			byKey[k] = len(g.Symbols)
			remap[i] = len(g.Symbols)
			g.Symbols = append(g.Symbols, s)
		}
		for _, e := range r.edges {
			e.From, e.To = remap[e.From], remap[e.To]
			k := ek{e.From, e.To, e.Class}
			if j, ok := edges[k]; ok {
				g.Edges[j].Count += e.Count
				continue
			}
			edges[k] = len(g.Edges)
			g.Edges = append(g.Edges, e)
		}
	}
}

func ensureAmalgamation(ctx context.Context, src, buildDir string, cfgArgs []string, opt *Options) (time.Duration, error) {
	done := filepath.Join(buildDir, ".kcook-ok")
	if _, err := os.Stat(done); err == nil {
		return 0, nil
	}
	t := time.Now()
	if err := os.RemoveAll(buildDir); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return 0, err
	}
	run := func(name string, argv ...string) error {
		opt.logf("%s in %s", strings.Join(argv, " "), buildDir)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = buildDir
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("clangref: %s: %w\n%s", name, err, tail(out.String(), 3000))
		}
		return nil
	}
	if err := run("configure", append([]string{filepath.Join(src, "configure")}, cfgArgs...)...); err != nil {
		return 0, err
	}
	if err := run("make sqlite3.c", "make", "sqlite3.c"); err != nil {
		return 0, err
	}
	if err := os.WriteFile(done, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return 0, err
	}
	return time.Since(t), nil
}

func BuildFlags(makefile string, syntaxOnly bool) ([]string, error) {
	b, err := os.ReadFile(makefile)
	if err != nil {
		return nil, err
	}
	var flags []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(b), "\n") {
		name, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(name), "?+:"))
		switch name {
		case "OPT_FEATURE_FLAGS":
		case "T.cc", "SHELL_OPT":
			if syntaxOnly {
				continue
			}
		default:
			continue
		}
		for f := range strings.FieldsSeq(val) {
			if strings.HasPrefix(f, "-D") && !seen[f] {
				seen[f] = true
				flags = append(flags, f)
			}
		}
	}
	if len(flags) == 0 {
		return nil, fmt.Errorf("clangref: no OPT_FEATURE_FLAGS in %s", makefile)
	}
	return flags, nil
}

func TreeHash(root string) (string, error) {
	h := sha256.New()
	var files []string
	for _, top := range []string{"src", "ext", "tool", "autosetup"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	for _, f := range []string{"main.mk", "Makefile.in", "auto.def", "configure", "VERSION", "manifest", "manifest.uuid", "manifest.tags", "sqlite3.pc.in"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			files = append(files, filepath.Join(root, f))
		}
	}
	sort.Strings(files)
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		rel, _ := filepath.Rel(root, p)
		h.Write(fmt.Appendf(nil, "%s\x00%d\x00", filepath.ToSlash(rel), len(b)))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashStrings(s ...string) string {
	h := sha256.Sum256([]byte(strings.Join(s, "\x00")))
	return hex.EncodeToString(h[:])
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

type amalgMapper struct {
	src, build string
	byBase     map[string][]string
	mu         sync.Mutex
	memo       map[string]string
}

func newAmalgMapper(src, build string) *amalgMapper {
	m := &amalgMapper{src: src, build: build, byBase: map[string][]string{}, memo: map[string]string{}}
	for _, top := range []string{"src", "ext"} {
		_ = filepath.WalkDir(filepath.Join(src, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			switch filepath.Ext(p) {
			case ".c", ".h", ".y", ".in":
				rel, _ := filepath.Rel(src, p)
				m.byBase[d.Name()] = append(m.byBase[d.Name()], filepath.ToSlash(rel))
			}
			return nil
		})
	}
	return m
}

func (m *amalgMapper) Map(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.memo[name]; ok {
		return r
	}
	r := m.resolve(name)
	m.memo[name] = r
	return r
}

func (m *amalgMapper) resolve(name string) string {
	if name == "" || strings.HasPrefix(name, "<") {
		return ""
	}
	if filepath.IsAbs(name) {
		if within(name, m.src) {
			rel, _ := filepath.Rel(m.src, name)
			return filepath.ToSlash(rel)
		}
		if !within(name, m.build) {
			return name
		}
	}
	base := path.Base(filepath.ToSlash(name))
	cands := m.byBase[base]
	switch len(cands) {
	case 0:
		return "gen/" + base
	case 1:
		return cands[0]
	}
	for _, copyPath := range []string{filepath.Join(m.build, "tsrc", base), filepath.Join(m.build, base)} {
		want, err := os.ReadFile(copyPath)
		if err != nil {
			continue
		}
		for _, c := range cands {
			if got, err := os.ReadFile(filepath.Join(m.src, filepath.FromSlash(c))); err == nil && bytes.Equal(got, want) {
				return c
			}
		}
	}
	for _, c := range cands {
		if strings.HasPrefix(c, "src/") {
			return c
		}
	}
	return cands[0]
}
