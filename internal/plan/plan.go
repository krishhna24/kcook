package plan

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/krishhna24/kcook/internal/llm"
)

type Kind string

const (
	KindNew    Kind = "new"
	KindModify Kind = "modify"
)

type Registration struct {
	Table string `json:"table"`
	Line  string `json:"line"`
}

type Unit struct {
	File              string        `json:"file"`
	Symbol            string        `json:"symbol"`
	Kind              Kind          `json:"kind"`
	Signature         string        `json:"signature"`
	Description       string        `json:"description"`
	Steps             []string      `json:"steps"`
	ReferencedSymbols []string      `json:"referenced_symbols"`
	Guards            []string      `json:"guards"`
	Registration      *Registration `json:"registration"`
}

type Plan struct {
	Strategy StrategyID `json:"strategy"`
	Summary  string     `json:"summary"`
	Units    []Unit     `json:"units"`
	Meta     *Meta      `json:"meta,omitempty"`
}

type Meta struct {
	PromptVersion string         `json:"prompt_version"`
	TemplateHash  string         `json:"template_hash"`
	PromptHash    string         `json:"prompt_hash"`
	Model         string         `json:"model"`
	CassetteKey   string         `json:"cassette_key"`
	StopReason    llm.StopReason `json:"stop_reason"`
	Usage         llm.Usage      `json:"usage"`
	Edited        bool           `json:"edited,omitempty"`
}

//go:embed plan.schema.json
var Schema []byte

type body struct {
	Strategy StrategyID `json:"strategy"`
	Summary  string     `json:"summary"`
	Units    []Unit     `json:"units"`
}

func Parse(data []byte) (Plan, error) {
	var b body
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return Plan{}, fmt.Errorf("plan: %w", err)
	}
	if dec.More() {
		return Plan{}, errors.New("plan: trailing data after the JSON object")
	}
	p := Plan{Strategy: b.Strategy, Summary: b.Summary, Units: b.Units}
	return p, p.Validate()
}

func ParseFile(data []byte) (Plan, error) {
	var p Plan
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Plan{}, fmt.Errorf("plan: %w", err)
	}
	return p, p.Validate()
}

func (p Plan) JSON() []byte {
	b, _ := json.MarshalIndent(p, "", "  ")
	return append(b, '\n')
}

var cIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p Plan) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("plan: "+format, a...)) }
	if _, ok := strategyByID[p.Strategy]; !ok {
		bad("unknown strategy %q", p.Strategy)
	}
	if strings.TrimSpace(p.Summary) == "" {
		bad("summary is empty")
	}
	if len(p.Units) == 0 {
		bad("no units")
	}
	regs := 0
	seen := map[string]bool{}
	for i, u := range p.Units {
		where := fmt.Sprintf("units[%d] (%s)", i, u.Symbol)
		if u.File == "" {
			bad("%s: file is empty", where)
		}
		if !cIdent.MatchString(u.Symbol) {
			bad("%s: symbol %q is not a C identifier", where, u.Symbol)
		}
		if u.Kind != KindNew && u.Kind != KindModify {
			bad("%s: kind %q must be new or modify", where, u.Kind)
		}
		if strings.TrimSpace(u.Description) == "" {
			bad("%s: description is empty", where)
		}
		key := u.File + "\x00" + u.Symbol
		if seen[key] {
			bad("%s: %s appears twice in %s", where, u.Symbol, u.File)
		}
		seen[key] = true
		for j, r := range u.ReferencedSymbols {
			if strings.TrimSpace(r) == "" {
				bad("%s: referenced_symbols[%d] is empty", where, j)
			}
		}
		if r := u.Registration; r != nil {
			regs++
			if !cIdent.MatchString(r.Table) {
				bad("%s: registration table %q is not a C identifier", where, r.Table)
			}
			if strings.TrimSpace(r.Line) == "" {
				bad("%s: registration line is empty", where)
			}
		}
	}
	if len(p.Units) > 0 && regs == 0 {
		bad("no unit registers the SQL function")
	}
	return errors.Join(errs...)
}

func (p Plan) ID() string {
	b, _ := json.Marshal(body{Strategy: p.Strategy, Summary: p.Summary, Units: p.Units})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func cleanPath(p string) (string, bool) {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':') {
		return p, false
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") {
		return c, false
	}
	return c, true
}
