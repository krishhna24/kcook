package index

import (
	"fmt"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsc "github.com/tree-sitter/tree-sitter-c/bindings/go"
)

var cLanguage = sitter.NewLanguage(tsc.Language())

type Parser struct {
	p *sitter.Parser
}

func NewParser() (*Parser, error) {
	p := sitter.NewParser()
	if err := p.SetLanguage(cLanguage); err != nil {
		p.Close()
		return nil, fmt.Errorf("set tree-sitter language: %w", err)
	}
	return &Parser{p: p}, nil
}

func (p *Parser) Close() { p.p.Close() }

type ParsedFile struct {
	File       File
	Src        []byte
	Tree       *sitter.Tree
	ErrorCount int
}

func (p *Parser) Parse(f File, src []byte) (*ParsedFile, error) {
	tree := p.p.Parse(src, nil)
	if tree == nil {
		return nil, fmt.Errorf("parse %s: tree-sitter returned no tree", f.Path)
	}
	return &ParsedFile{
		File:       f,
		Src:        src,
		Tree:       tree,
		ErrorCount: countErrors(tree.RootNode()),
	}, nil
}

func (pf *ParsedFile) Close() { pf.Tree.Close() }

func (pf *ParsedFile) Text(n *sitter.Node) string { return n.Utf8Text(pf.Src) }

func Line(n *sitter.Node) int { return int(n.StartPosition().Row) + 1 }

func countErrors(n *sitter.Node) int {
	if n == nil {
		return 0
	}
	c := n.Walk()
	defer c.Close()

	count := 0
	for {
		node := c.Node()
		if node.IsError() || node.IsMissing() {
			count++
		}
		if node.HasError() && c.GotoFirstChild() {
			continue
		}
		for !c.GotoNextSibling() {
			if !c.GotoParent() {
				return count
			}
		}
	}
}
