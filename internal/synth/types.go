package synth

import (
	"fmt"
	"strings"
)

type Example struct {
	SQL      string `json:"sql"`
	Expected string `json:"expected,omitempty"`
	Null     bool   `json:"null,omitempty"`
}

type Spec struct {
	Name        string    `json:"name"`
	Category    string    `json:"category"`
	Signature   string    `json:"signature"`
	NArgs       []int     `json:"nargs"`
	ArgTypes    []string  `json:"arg_types"`
	Returns     string    `json:"returns"`
	Description string    `json:"description"`
	Examples    []Example `json:"examples"`
	Macro       string    `json:"macro,omitempty"`
	Table       string    `json:"table,omitempty"`
}

type Sibling struct {
	SQLName      string `json:"sql_name"`
	Callback     string `json:"callback"`
	File         string `json:"file"`
	Line         int    `json:"line"`
	Macro        string `json:"macro"`
	Table        string `json:"table"`
	Registration string `json:"registration"`
	Score        int    `json:"score"`
	Source       string `json:"source,omitempty"`
}

type Template struct {
	Lines   []string `json:"lines"`
	Support []string `json:"support"`
}

const Hole = "<HOLE>"

type Decl struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"`
	Text string `json:"text"`
}

type Brief struct {
	Spec               Spec       `json:"spec"`
	Siblings           []Sibling  `json:"siblings"`
	Templates          []Template `json:"templates"`
	Decls              []Decl     `json:"decls"`
	TargetFile         string     `json:"target_file"`
	RegistrationGuards []string   `json:"registration_guards,omitempty"`
	CallbackGuards     []string   `json:"callback_guards,omitempty"`
}

func (b *Brief) Sibling(callback string) (Sibling, bool) {
	for _, s := range b.Siblings {
		if s.Callback == callback {
			return s, true
		}
	}
	return Sibling{}, false
}

type Unit struct {
	ID           string   `json:"id"`
	File         string   `json:"file"`
	Callback     string   `json:"callback"`
	SQLName      string   `json:"sql_name"`
	Signature    string   `json:"signature"`
	Steps        []string `json:"steps,omitempty"`
	CodeElements []string `json:"code_elements,omitempty"`
	Registration string   `json:"registration,omitempty"`
	Anchor       string   `json:"anchor,omitempty"`
	Table        string   `json:"table,omitempty"`
}

type Code struct {
	Helpers      []string `json:"helpers,omitempty"`
	Callback     string   `json:"callback"`
	Registration string   `json:"registration,omitempty"`
}

func (c Code) Text() string {
	var parts []string
	for _, h := range c.Helpers {
		parts = append(parts, strings.TrimSpace(h))
	}
	parts = append(parts, strings.TrimSpace(c.Callback))
	return strings.Join(parts, "\n\n")
}

type Mode string

const (
	ModeTemplate Mode = "template"
	ModeFree     Mode = "free"
)

type FailureLine struct {
	Stage    string `json:"stage"`
	Kind     string `json:"kind"`
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
	Raw      string `json:"raw,omitempty"`
}

type Row struct {
	Input    string `json:"input"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
}

type FixHint struct {
	Kind    string `json:"kind"`
	Failure string `json:"failure"`
	Fix     string `json:"fix"`
}

type Feedback struct {
	Failures    []FailureLine `json:"failures"`
	Rows        []Row         `json:"rows,omitempty"`
	Decls       []Decl        `json:"decls,omitempty"`
	Suggestions []string      `json:"suggestions,omitempty"`
	Fixes       []FixHint     `json:"fixes,omitempty"`
	Note        string        `json:"note,omitempty"`
}

type Exemplar struct {
	SQLName  string `json:"sql_name"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
	Code     string `json:"code"`
}

type FormatError struct{ Msg string }

func (e *FormatError) Error() string { return "synth: malformed model reply: " + e.Msg }

func formatErr(f string, a ...any) error { return &FormatError{Msg: fmt.Sprintf(f, a...)} }
