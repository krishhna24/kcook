package index

import (
	"fmt"
	"sync"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

const refQuery = `
(call_expression function: (identifier) @call)
(identifier) @ident
(type_identifier) @type
(declaration) @decl
(parameter_declaration) @param
(type_definition) @tdef
(function_definition) @fdef
`

var compiledRefQuery = sync.OnceValues(func() (*refQ, error) {
	q, qerr := sitter.NewQuery(cLanguage, refQuery)
	if qerr != nil {
		return nil, fmt.Errorf("compile ref query: %w", *qerr)
	}
	capture := func(name string) uint {
		i, _ := q.CaptureIndexForName(name)
		return i
	}
	return &refQ{
		q:     q,
		call:  capture("call"),
		ident: capture("ident"),
		typ:   capture("type"),
		decl:  capture("decl"),
		param: capture("param"),
		tdef:  capture("tdef"),
		fdef:  capture("fdef"),
	}, nil
})

type refQ struct {
	q                       *sitter.Query
	call, ident, typ        uint
	decl, param, tdef, fdef uint
}
