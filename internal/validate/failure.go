package validate

import (
	"fmt"
	"strings"
)

type Level int

const (
	L1 Level = 1
	L2 Level = 2
	L3 Level = 3
)

func (l Level) String() string { return fmt.Sprintf("L%d", int(l)) }

type Stage string

const (
	StageSyntax      Stage = "syntax"
	StageCompliance  Stage = "compliance"
	StageBuild       Stage = "build"
	StageSQL         Stage = "sql"
	StageTestfixture Stage = "testfixture"
	StageBoundary    Stage = "boundary"
	StageConsistency Stage = "consistency"
)

func (s Stage) Level() Level {
	switch s {
	case StageSyntax:
		return L1
	case StageCompliance, StageBuild:
		return L2
	default:
		return L3
	}
}

type Kind string

const (
	KindSyntax              Kind = "syntax"
	KindUndeclared          Kind = "undeclared_identifier"
	KindTypeMismatch        Kind = "type_mismatch"
	KindRedefinition        Kind = "redefinition"
	KindCompileError        Kind = "compile_error"
	KindLinkError           Kind = "link_error"
	KindBuildError          Kind = "build_error"
	KindRegistrationMissing Kind = "registration_missing"
	KindCompliance          Kind = "compliance"
	KindWrongResult         Kind = "wrong_result"
	KindSQLError            Kind = "sql_error"
	KindCrash               Kind = "crash"
	KindTimeout             Kind = "timeout"
	KindSanitizer           Kind = "sanitizer"
	KindInfra               Kind = "infra"
)

type Failure struct {
	Level   Level
	Stage   Stage
	Kind    Kind
	File    string
	Line    int
	Col     int
	Symbol  string
	Message string
	Raw     string
}

func (f Failure) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s %s", f.Level, f.Stage, f.Kind)
	if f.File != "" {
		fmt.Fprintf(&b, " %s", f.File)
		if f.Line > 0 {
			fmt.Fprintf(&b, ":%d", f.Line)
		}
	}
	if f.Symbol != "" {
		fmt.Fprintf(&b, " [%s]", f.Symbol)
	}
	fmt.Fprintf(&b, ": %s", f.Message)
	return b.String()
}
