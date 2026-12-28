package plan

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"strings"
	"text/template"

	"github.com/krishhna24/kcook/internal/characterize"
)

const PromptVersion = "v1"

//go:embed prompts/*.tmpl
var promptFS embed.FS

type prompts struct {
	version      string
	system, user *template.Template
	hash         string
}

var funcs = template.FuncMap{
	"join": strings.Join,
	"add1": func(i int) int { return i + 1 },
}

func loadPrompts(version string) (*prompts, error) {
	h := sha256.New()
	h.Write([]byte("kcook-plan-prompt\x00" + version + "\x00"))
	parse := func(name string) (*template.Template, error) {
		src, err := promptFS.ReadFile("prompts/" + name + "." + version + ".tmpl")
		if err != nil {
			return nil, fmt.Errorf("plan: prompt %s %s: %w", name, version, err)
		}
		h.Write(src)
		h.Write([]byte{0})
		return template.New(name).Funcs(funcs).Option("missingkey=error").Parse(string(src))
	}
	sys, err := parse("system")
	if err != nil {
		return nil, err
	}
	usr, err := parse("user")
	if err != nil {
		return nil, err
	}
	h.Write(Schema)
	return &prompts{version: version, system: sys, user: usr, hash: hex.EncodeToString(h.Sum(nil))}, nil
}

type promptData struct {
	Engine      string
	Signature   string
	Request     characterize.Request
	Items       []characterize.ContextItem
	TargetFiles []characterize.TargetFile
	Guards      characterize.Guards
	Related     []characterize.RelatedFunction
	Templates   []characterize.Template
	Hole        string
	Strategy    Strategy
}

var engineNames = map[string]string{"sqlite": "SQLite"}

func newPromptData(req characterize.Request, bundle characterize.ContextBundle, opts Options) promptData {
	eng := engineNames[req.Engine]
	if eng == "" {
		eng = req.Engine
	}
	return promptData{
		Engine:      eng,
		Signature:   req.Signature.String(req.Name),
		Request:     req,
		Items:       bundle.Items,
		TargetFiles: bundle.TargetFiles,
		Guards:      bundle.Guards,
		Related:     opts.Related,
		Templates:   opts.Templates,
		Hole:        characterize.Hole,
	}
}

func (p *prompts) render(d promptData) (system, user string, err error) {
	var a, b bytes.Buffer
	if err := p.system.Execute(&a, d); err != nil {
		return "", "", fmt.Errorf("plan: render system prompt: %w", err)
	}
	if err := p.user.Execute(&b, d); err != nil {
		return "", "", fmt.Errorf("plan: render user prompt: %w", err)
	}
	return strings.TrimSpace(a.String()), strings.TrimSpace(b.String()), nil
}

func renderedHash(system, user string) string {
	sum := sha256.Sum256([]byte(system + "\x00" + user))
	return hex.EncodeToString(sum[:])
}
