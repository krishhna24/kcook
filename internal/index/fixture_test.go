package index

import (
	"os"
	"path/filepath"
	"testing"
)

var fixtureFiles = []string{"src/date.c", "src/func.c", "src/minidb.h", "src/util.c"}

func parseFixture(t *testing.T, p *Parser, rel string) *ParsedFile {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(fixtureRoot, rel))
	if err != nil {
		t.Fatal(err)
	}
	pf, err := p.Parse(File{Path: rel, Lang: LangC}, src)
	if err != nil {
		t.Fatal(err)
	}
	return pf
}

func extractFixture(t *testing.T) ([]Symbol, []Ref) {
	t.Helper()
	p, err := NewParser()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var syms []Symbol
	var refs []Ref
	for _, rel := range fixtureFiles {
		pf := parseFixture(t, p, rel)
		s, r, err := Extract(pf, ScanGuards(pf.Src))
		pf.Close()
		if err != nil {
			t.Fatalf("Extract(%s): %v", rel, err)
		}
		syms = append(syms, s...)
		refs = append(refs, r...)
	}
	return syms, refs
}

func findSymbol(syms []Symbol, file, name string, kind SymbolKind) (Symbol, bool) {
	for _, s := range syms {
		if s.File == file && s.Name == name && s.Kind == kind {
			return s, true
		}
	}
	return Symbol{}, false
}
