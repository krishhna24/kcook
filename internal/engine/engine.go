package engine

import (
	"time"

	"github.com/krishhna24/kcook/internal/index"
)

type Registration struct {
	SQLName   string
	Macro     string
	Table     string
	File      string
	Line      int
	NArg      int
	NArgRaw   string
	NArgOK    bool
	Callbacks map[string]string
	Derived   bool
	Args      []string
	Guards    []string
}

func (r Registration) Primary() string {
	if f := r.Callbacks["xFunc"]; f != "" {
		return f
	}
	return r.Callbacks["xStep"]
}

type Adapter interface {
	Name() string
	Registrations(ix *index.Index) ([]Registration, error)
}

type Workspace struct {
	Src   string
	Build string
}

type Command struct {
	Name    string
	Argv    []string
	Dir     string
	Env     []string
	Stdin   string
	Timeout time.Duration
}

type SourceFile struct {
	Path string
	Src  []byte
}

type Violation struct {
	Rule    string
	Kind    string
	File    string
	Line    int
	Symbol  string
	Message string
}

type ComplianceRule interface {
	ID() string
	Check(f SourceFile) []Violation
}

type Validator interface {
	Conventions() []ComplianceRule
	SyntaxPrep(ws Workspace) []Command
	SyntaxCheck(ws Workspace, file string) Command
	BuildSteps(ws Workspace) []Command
	SQLCommand(ws Workspace, dir, sql string) (cmd Command, ok bool)
}

type TestSuite interface {
	HarnessSteps(ws Workspace) (cmds []Command, why string)
	SelectTests(ws Workspace, base string, changed []string, limit int) TestSelection
	TestCommand(ws Workspace, dir, testFile string) (cmd Command, progress string)
}

type TestSelection struct {
	Files    []string
	Keywords []string
	Rule     string
}

type FunctionShape struct {
	SQLName       string
	NArg          int
	Aggregate     bool
	Window        bool
	WindowOnly    bool
	Inverse       bool
	Deterministic bool
	TimeDependent bool
}

type Sanitizer interface {
	SanitizerProbe(dir string) []Command
	SanitizerSteps(ws Workspace) (cmds []Command, writable []string, why string)
	ScriptCommand(ws Workspace, dir, sql string, sanitized bool) (cmd Command, ok bool)
	SourceLocation(ws Workspace, file string, line int) (rel string, srcLine int, ok bool)
}
