package synth

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/krishhna24/kcook/internal/llm"
)

const PromptVersion = "synth/v1"

//go:embed prompts/v1/*.tmpl
var promptFS embed.FS

var prompts = template.Must(template.New("").Funcs(template.FuncMap{"join": strings.Join}).ParseFS(promptFS, "prompts/v1/*.tmpl"))

const (
	DefaultMaxTokens  = 16384
	DefaultDeclBudget = 12000
	maxSourceBytes    = 6000
)

type Synthesizer struct {
	Client      llm.Client
	Model       string
	MaxTokens   int
	Effort      string
	Temperature *float64
	Policy      ModePolicy
	DeclBudget  int
	Engine      string
}

type Request struct {
	Brief         *Brief
	Unit          Unit
	Failures      int
	Previous      *Code
	Feedback      *Feedback
	Exemplars     []Exemplar
	Summary       string
	FormatProblem string
}

type Result struct {
	Code       Code
	Mode       Mode
	ModeReason string
	Template   *Template
	Anchor     *Sibling
	Response   llm.Response
}

func (s *Synthesizer) Generate(ctx context.Context, r Request) (Result, error) {
	tmpl, anchor := pickTemplate(r.Brief, r.Unit)
	mode, why := s.Policy.Mode(r.Unit.ID, r.Failures, tmpl != nil)
	res := Result{Mode: mode, ModeReason: why, Anchor: anchor}
	if mode == ModeTemplate {
		res.Template = tmpl
	}
	system, user, err := s.Render(r, res)
	if err != nil {
		return res, err
	}
	maxTok := s.MaxTokens
	if maxTok <= 0 {
		maxTok = DefaultMaxTokens
	}
	resp, err := s.Client.Complete(ctx, llm.Request{
		Model:       s.Model,
		System:      system,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: user}},
		MaxTokens:   maxTok,
		Effort:      s.Effort,
		Temperature: s.Temperature,
	})
	res.Response = resp
	if err != nil {
		return res, err
	}
	if resp.StopReason == llm.StopMaxTokens {
		return res, formatErr("the reply was cut off at %d tokens; send shorter code", maxTok)
	}
	res.Code, err = ParseCode(resp.Content, r.Unit)
	return res, err
}

type promptData struct {
	Version, Engine, Hole string
	Spec                  Spec
	Unit                  Unit
	Mode                  Mode
	Template              *Template
	Siblings              []Sibling
	Example               *Sibling
	Decls                 []Decl
	Exemplars             []Exemplar
	Summary               string
	Previous              *Code
	Feedback              *Feedback
	FormatProblem         string
}

func (s *Synthesizer) Render(r Request, res Result) (system, user string, err error) {
	engine := s.Engine
	if engine == "" {
		engine = "sqlite"
	}
	d := promptData{
		Version: PromptVersion, Engine: engine, Hole: Hole,
		Spec: r.Brief.Spec, Unit: r.Unit, Mode: res.Mode, Template: res.Template,
		Siblings: r.Brief.Siblings[:min(4, len(r.Brief.Siblings))], Decls: s.budgetDecls(r.Brief.Decls),
		Exemplars: r.Exemplars, Summary: r.Summary, Previous: r.Previous, Feedback: r.Feedback,
		FormatProblem: r.FormatProblem,
	}
	if res.Mode == ModeFree && res.Anchor != nil && res.Anchor.Source != "" {
		ex := *res.Anchor
		if len(ex.Source) > maxSourceBytes {
			ex.Source = ex.Source[:maxSourceBytes] + "\n/* ... truncated ... */"
		}
		d.Example = &ex
	}
	var sb, ub bytes.Buffer
	if err := prompts.ExecuteTemplate(&sb, "system.tmpl", d); err != nil {
		return "", "", fmt.Errorf("synth: render system prompt: %w", err)
	}
	if err := prompts.ExecuteTemplate(&ub, "unit.tmpl", d); err != nil {
		return "", "", fmt.Errorf("synth: render unit prompt: %w", err)
	}
	return strings.TrimSpace(sb.String()), strings.TrimSpace(ub.String()) + "\n", nil
}

func (s *Synthesizer) budgetDecls(ds []Decl) []Decl {
	budget := s.DeclBudget
	if budget <= 0 {
		budget = DefaultDeclBudget
	}
	var out []Decl
	used := 0
	for _, d := range ds {
		if used+len(d.Text) > budget {
			break
		}
		used += len(d.Text)
		out = append(out, d)
	}
	return out
}

func pickTemplate(b *Brief, u Unit) (*Template, *Sibling) {
	var anchor *Sibling
	if s, ok := b.Sibling(u.Anchor); ok {
		anchor = &s
	} else if len(b.Siblings) > 0 {
		s := b.Siblings[0]
		anchor = &s
	}
	order := []string{}
	if anchor != nil {
		order = append(order, anchor.Callback)
	}
	for _, s := range b.Siblings {
		order = append(order, s.Callback)
	}
	for _, cb := range order {
		for i := range b.Templates {
			if slices.Contains(b.Templates[i].Support, cb) {
				t := b.Templates[i]
				return &t, anchor
			}
		}
	}
	return nil, anchor
}
