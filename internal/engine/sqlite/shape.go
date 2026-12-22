package sqlite

import (
	"strings"

	"github.com/krishhna24/kcook/internal/engine"
)

var deterministicMacros = map[string]bool{
	"FUNCTION": true, "FUNCTION2": true, "MFUNCTION": true, "JFUNCTION": true,
	"INLINE_FUNC": true, "TEST_FUNC": true, "PURE_DATE": true, "LIKEFUNC": true,
	"INTERNAL_FUNCTION": true,
}

func Shape(r engine.Registration) engine.FunctionShape {
	s := engine.FunctionShape{SQLName: r.SQLName, NArg: r.NArg}
	if !r.NArgOK {
		s.NArg = -1
	}
	switch {
	case r.Macro == "WAGGREGATE":
		s.Aggregate, s.Window = true, true
		inv := r.Callbacks["xInverse"]
		s.Inverse = inv != "" && inv != "0"
	case strings.HasPrefix(r.Macro, "WINDOWFUNC"):
		s.Window, s.WindowOnly = true, true
		s.Inverse = r.Callbacks["xInverse"] != ""
	case r.Callbacks["xStep"] != "":
		s.Aggregate, s.Window = true, true
		s.Inverse = r.Callbacks["xInverse"] != ""
	default:
		s.Deterministic = deterministicMacros[r.Macro]
		s.TimeDependent = r.Macro == "PURE_DATE"
	}
	return s
}
