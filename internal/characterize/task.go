package characterize

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Category string

const (
	Scalar    Category = "scalar"
	Aggregate Category = "aggregate"
	Window    Category = "window"
)

type SQLType string

const (
	TypeAny     SQLType = "any"
	TypeInteger SQLType = "integer"
	TypeReal    SQLType = "real"
	TypeNumeric SQLType = "numeric"
	TypeText    SQLType = "text"
	TypeBlob    SQLType = "blob"
	TypeNull    SQLType = "null"
)

var sqlTypes = map[SQLType]bool{
	TypeAny: true, TypeInteger: true, TypeReal: true,
	TypeNumeric: true, TypeText: true, TypeBlob: true, TypeNull: true,
}

type Arg struct {
	Name     string  `yaml:"name" json:"name"`
	Type     SQLType `yaml:"type" json:"type"`
	Optional bool    `yaml:"optional,omitempty" json:"optional,omitempty"`
	Variadic bool    `yaml:"variadic,omitempty" json:"variadic,omitempty"`
}

type Signature struct {
	Args    []Arg   `yaml:"args" json:"args"`
	Returns SQLType `yaml:"returns" json:"returns"`
}

func (s Signature) NArgs() []int {
	required := 0
	for _, a := range s.Args {
		if a.Variadic {
			return []int{-1}
		}
		if !a.Optional {
			required++
		}
	}
	out := []int{}
	for n := required; n <= len(s.Args); n++ {
		out = append(out, n)
	}
	return out
}

func (s Signature) String(name string) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('(')
	for i, a := range s.Args {
		part := a.Name + " " + string(a.Type)
		if a.Variadic {
			part += ", ..."
		}
		switch {
		case a.Optional && i > 0:
			b.WriteString(" [, " + part + "]")
			continue
		case a.Optional:
			b.WriteString("[" + part + "]")
			continue
		case i > 0:
			b.WriteString(", ")
		}
		b.WriteString(part)
	}
	b.WriteString(") -> ")
	b.WriteString(string(s.Returns))
	return b.String()
}

type Example struct {
	SQL      string `yaml:"sql" json:"sql"`
	Expected string `yaml:"expected" json:"expected,omitempty"`
	Null     bool   `yaml:"-" json:"null,omitempty"`
}

func (e *Example) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: an example must be a mapping with sql and expected", n.Line)
	}
	var sawExpected bool
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "sql":
			if err := v.Decode(&e.SQL); err != nil {
				return err
			}
		case "expected":
			sawExpected = true
			if v.Tag == "!!null" {
				e.Null = true
				continue
			}
			if v.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: expected must be a scalar (quote it to be safe)", v.Line)
			}
			e.Expected = v.Value
		default:
			return fmt.Errorf("line %d: field %s not found in type characterize.Example", k.Line, k.Value)
		}
	}
	if !sawExpected {
		return fmt.Errorf("line %d: example %q has no expected value (use `expected: null` for SQL NULL)", n.Line, e.SQL)
	}
	return nil
}

type Hints struct {
	Macro string `yaml:"macro,omitempty" json:"macro,omitempty"`
	Table string `yaml:"table,omitempty" json:"table,omitempty"`
}

type Task struct {
	Name        string    `yaml:"name"`
	Engine      string    `yaml:"engine"`
	Category    Category  `yaml:"category"`
	Signature   Signature `yaml:"signature"`
	Description string    `yaml:"description"`
	Examples    []Example `yaml:"examples"`
	Hints       Hints     `yaml:"hints,omitempty"`
	Mask        []string  `yaml:"mask,omitempty"`
}

var (
	sqlNameRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
	cNameRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	engines   = map[string]bool{"sqlite": true}
)

func ParseTask(data []byte) (Task, error) {
	var t Task
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		if errors.Is(err, io.EOF) {
			return Task{}, errors.New("task: empty document")
		}
		return Task{}, fmt.Errorf("task: %w", err)
	}
	if err := t.Validate(); err != nil {
		return Task{}, err
	}
	return t, nil
}

func LoadTask(path string) (Task, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Task{}, err
	}
	t, err := ParseTask(data)
	if err != nil {
		return Task{}, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

func (t Task) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("task: "+format, a...)) }

	if !sqlNameRE.MatchString(t.Name) {
		bad("name %q must match %s", t.Name, sqlNameRE)
	}
	if !engines[t.Engine] {
		bad("engine %q is not supported (want one of: sqlite)", t.Engine)
	}
	switch t.Category {
	case Scalar, Aggregate, Window:
	default:
		bad("category %q must be scalar, aggregate or window", t.Category)
	}
	if t.Signature.Returns == "" {
		bad("signature.returns is required")
	} else if !sqlTypes[t.Signature.Returns] {
		bad("signature.returns %q is not a known type", t.Signature.Returns)
	}
	seen := map[string]bool{}
	sawOptional := false
	for i, a := range t.Signature.Args {
		if a.Name == "" {
			bad("signature.args[%d]: name is required", i)
		} else if seen[a.Name] {
			bad("signature.args[%d]: duplicate name %q", i, a.Name)
		}
		seen[a.Name] = true
		if !sqlTypes[a.Type] || a.Type == TypeNull {
			bad("signature.args[%d] (%s): type %q is not a valid argument type", i, a.Name, a.Type)
		}
		if a.Variadic && i != len(t.Signature.Args)-1 {
			bad("signature.args[%d] (%s): only the last argument may be variadic", i, a.Name)
		}
		if a.Variadic && a.Optional {
			bad("signature.args[%d] (%s): variadic already means optional; set only one", i, a.Name)
		}
		if a.Optional {
			sawOptional = true
		} else if sawOptional && !a.Variadic {
			bad("signature.args[%d] (%s): a required argument cannot follow an optional one", i, a.Name)
		}
	}
	if strings.TrimSpace(t.Description) == "" {
		bad("description is required")
	}
	if len(t.Examples) == 0 {
		bad("at least one example is required")
	}
	for i, e := range t.Examples {
		if strings.TrimSpace(e.SQL) == "" {
			bad("examples[%d]: sql is required", i)
		}
	}
	if t.Hints.Macro != "" && !cNameRE.MatchString(t.Hints.Macro) {
		bad("hints.macro %q is not a C identifier", t.Hints.Macro)
	}
	if t.Hints.Table != "" && !cNameRE.MatchString(t.Hints.Table) {
		bad("hints.table %q is not a C identifier", t.Hints.Table)
	}
	for i, m := range t.Mask {
		if !cNameRE.MatchString(m) {
			bad("mask[%d] %q is not a C identifier", i, m)
		}
	}
	return errors.Join(errs...)
}

type Request struct {
	Name        string    `json:"name"`
	Engine      string    `json:"engine"`
	Category    Category  `json:"category"`
	Signature   Signature `json:"signature"`
	NArgs       []int     `json:"nargs"`
	Description string    `json:"description"`
	Examples    []Example `json:"examples"`
	Hints       Hints     `json:"hints"`
	Mask        []string  `json:"mask,omitempty"`
}

func (t Task) Request() Request {
	mask := slices.Compact(slices.Sorted(slices.Values(t.Mask)))
	return Request{
		Name:        t.Name,
		Engine:      t.Engine,
		Category:    t.Category,
		Signature:   t.Signature,
		NArgs:       t.Signature.NArgs(),
		Description: strings.TrimSpace(t.Description),
		Examples:    t.Examples,
		Hints:       t.Hints,
		Mask:        mask,
	}
}

func (r Request) Masked(name string) bool {
	i := sort.SearchStrings(r.Mask, name)
	return i < len(r.Mask) && r.Mask[i] == name
}
