package reforacle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Mapping struct {
	Engine        string              `json:"engine"`
	EngineVersion string              `json:"engine_version"`
	Groups        map[string][]string `json:"groups"`
	Functions     map[string]*FuncMap `json:"functions"`
	StrftimeSpecs map[string]string   `json:"strftime_specs,omitempty"`
}

const (
	StatusEquivalent    = "equivalent"
	StatusRewrite       = "rewrite"
	StatusNotComparable = "not_comparable"
)

type FuncMap struct {
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	Compare   string    `json:"compare,omitempty"`
	Tolerance float64   `json:"tolerance,omitempty"`
	Rules     []Rule    `json:"rules,omitempty"`
	SQLRules  []SQLRule `json:"sql_rules,omitempty"`
	Allow     []*Allow  `json:"allow,omitempty"`
}

type Rule struct {
	Arity         string            `json:"arity,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Rest          string            `json:"rest,omitempty"`
	Match         map[string]string `json:"match,omitempty"`
	Window        *bool             `json:"window,omitempty"`
	Template      string            `json:"template,omitempty"`
	NotComparable string            `json:"not_comparable,omitempty"`
	Compare       string            `json:"compare,omitempty"`
}

type SQLRule struct {
	Match         string `json:"match"`
	Compare       string `json:"compare,omitempty"`
	NotComparable string `json:"not_comparable,omitempty"`
	re            *regexp.Regexp
}

type Allow struct {
	ID     string   `json:"id"`
	SQL    string   `json:"sql,omitempty"`
	SQLite []string `json:"sqlite,omitempty"`
	Ref    []string `json:"ref,omitempty"`
	Reason string   `json:"reason"`
	Source string   `json:"source,omitempty"`
	re     *regexp.Regexp
}

func LoadMapping(path string) (*Mapping, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseMapping(data)
}

func ParseMapping(data []byte) (*Mapping, error) {
	var m Mapping
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("mapping: %w", err)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("mapping: %w", err)
	}
	return &m, nil
}

var validModes = map[string]bool{"": true, ModeValue: true, ModeJSON: true, ModeJSONExtract: true, ModeDatetime: true}

func (m *Mapping) validate() error {
	for name, f := range m.Functions {
		if f == nil {
			return fmt.Errorf("function %s: empty entry", name)
		}
		if name != strings.ToLower(name) {
			return fmt.Errorf("function %s: names must be lower case", name)
		}
		switch f.Status {
		case StatusEquivalent:
			for _, r := range f.Rules {
				if r.Template != "" || r.NotComparable != "" {
					return fmt.Errorf("function %s: equivalent entries may only restrict shapes, not rewrite", name)
				}
			}
		case StatusRewrite:
			if len(f.Rules) == 0 {
				return fmt.Errorf("function %s: rewrite without rules", name)
			}
		case StatusNotComparable:
			if f.Reason == "" {
				return fmt.Errorf("function %s: not_comparable needs a reason", name)
			}
		default:
			return fmt.Errorf("function %s: bad status %q", name, f.Status)
		}
		if !validModes[f.Compare] {
			return fmt.Errorf("function %s: bad compare mode %q", name, f.Compare)
		}
		for i := range f.Rules {
			r := &f.Rules[i]
			if !validModes[r.Compare] {
				return fmt.Errorf("function %s rule %d: bad compare mode %q", name, i, r.Compare)
			}
			if _, _, err := parseArity(r.Arity); err != nil {
				return fmt.Errorf("function %s rule %d: %w", name, i, err)
			}
			for _, spec := range append(append([]string{}, r.Args...), r.Rest) {
				if err := checkKindSpec(spec); err != nil {
					return fmt.Errorf("function %s rule %d: %w", name, i, err)
				}
			}
			for pos, pat := range r.Match {
				if _, err := strconv.Atoi(pos); err != nil {
					return fmt.Errorf("function %s rule %d: match position %q", name, i, pos)
				}
				if _, err := compileMatcher(pat); err != nil {
					return fmt.Errorf("function %s rule %d: %w", name, i, err)
				}
			}
		}
		for i := range f.SQLRules {
			re, err := regexp.Compile(f.SQLRules[i].Match)
			if err != nil {
				return fmt.Errorf("function %s sql_rule %d: %w", name, i, err)
			}
			f.SQLRules[i].re = re
		}
		for _, a := range f.Allow {
			if a.ID == "" || a.Reason == "" {
				return fmt.Errorf("function %s: allow entries need an id and a reason", name)
			}
			constrained := 0
			if a.SQL != "" {
				re, err := regexp.Compile(a.SQL)
				if err != nil {
					return fmt.Errorf("function %s allow %s: %w", name, a.ID, err)
				}
				a.re = re
				constrained += 2
			}
			if constrains(a.SQLite) {
				constrained++
			}
			if constrains(a.Ref) {
				constrained++
			}
			if constrained < 2 {
				return fmt.Errorf("function %s allow %s: too broad (set sql, or both sqlite and ref)", name, a.ID)
			}
		}
	}
	for g, names := range m.Groups {
		for _, n := range names {
			if m.Functions[n] == nil {
				return fmt.Errorf("group %s: no mapping for %s", g, n)
			}
		}
	}
	return nil
}

func constrains(outcomes []string) bool {
	return len(outcomes) > 0 && (len(outcomes) != 1 || outcomes[0] != "*")
}

func parseArity(s string) (lo, hi int, err error) {
	if s == "" {
		return 0, -1, nil
	}
	if n, ok := strings.CutSuffix(s, "+"); ok {
		lo, err = strconv.Atoi(n)
		return lo, -1, err
	}
	if a, b, ok := strings.Cut(s, "-"); ok {
		if lo, err = strconv.Atoi(a); err != nil {
			return 0, 0, err
		}
		hi, err = strconv.Atoi(b)
		return lo, hi, err
	}
	lo, err = strconv.Atoi(s)
	return lo, lo, err
}

var kindNames = map[string]bool{
	"null": true, "int": true, "real": true, "real15": true, "number": true,
	"text": true, "numtext": true, "blob": true, "expr": true, "any": true,
}

func checkKindSpec(spec string) error {
	if spec == "" {
		return nil
	}
	for k := range strings.SplitSeq(spec, "|") {
		if !kindNames[k] {
			return fmt.Errorf("unknown argument kind %q", k)
		}
	}
	return nil
}

type argInfo struct {
	kind    string
	numtext bool
	real15  bool
	lit     string
}

func classifyArg(nodes []node) argInfo {
	s := sig(nodes)
	if len(s) == 1 && s[0].tok != nil {
		t := s[0].tok
		switch t.kind {
		case tString:
			v := unquoteString(t.text)
			_, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return argInfo{kind: "text", lit: v, numtext: err == nil && strings.TrimSpace(v) != "" && !strings.ContainsAny(v, "xXpP_")}
		case tBlob:
			return argInfo{kind: "blob", lit: t.text[2 : len(t.text)-1]}
		case tNumber:
			return numberArg(t.text)
		case tIdent:
			switch strings.ToUpper(t.text) {
			case "NULL":
				return argInfo{kind: "null"}
			case "TRUE":
				return argInfo{kind: "int", lit: "1"}
			case "FALSE":
				return argInfo{kind: "int", lit: "0"}
			}
		}
	}
	if len(s) == 2 && s[0].tok != nil && s[1].tok != nil && s[0].tok.kind == tPunct &&
		(s[0].tok.text == "-" || s[0].tok.text == "+") && s[1].tok.kind == tNumber {
		a := numberArg(s[1].tok.text)
		if s[0].tok.text == "-" {
			a.lit = "-" + a.lit
			if a.kind == "real" && s[1].tok.text == "9223372036854775808" {
				a.kind = "int"
			}
		}
		return a
	}
	return argInfo{kind: "expr"}
}

var maxInt64 = big.NewInt(1<<63 - 1)

func numberArg(text string) argInfo {
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		return argInfo{kind: "int", lit: text}
	}
	if !strings.ContainsAny(text, ".eE") {
		if i, ok := new(big.Int).SetString(text, 10); ok && i.Cmp(maxInt64) <= 0 {
			return argInfo{kind: "int", lit: text}
		}
		return argInfo{kind: "real", lit: text}
	}
	return argInfo{kind: "real", lit: text, real15: isReal15(text)}
}

func isReal15(text string) bool {
	if strings.ContainsAny(text, "eE") {
		return false
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return false
	}
	if a := math.Abs(f); f != 0 && (a < 1e-4 || a >= 1e15) {
		return false
	}
	digits := strings.TrimLeft(strings.ReplaceAll(text, ".", ""), "0")
	digits = strings.TrimRight(digits, "0")
	return len(digits) <= 15
}

func kindMatches(spec string, a argInfo) bool {
	if spec == "" {
		return true
	}
	for k := range strings.SplitSeq(spec, "|") {
		switch k {
		case "any":
			return true
		case "number":
			if a.kind == "int" || a.kind == "real" {
				return true
			}
		case "numtext":
			if a.kind == "text" && a.numtext {
				return true
			}
		case "real15":
			if a.kind == "real" && a.real15 {
				return true
			}
		default:
			if a.kind == k {
				return true
			}
		}
	}
	return false
}

var builtinMatchers = map[string]func(string) bool{
	"iso_datetime": isISODatetime,
	"no_digits": func(s string) bool {
		if strings.ContainsAny(s, "0123456789") {
			return false
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "now", "epoch", "infinity", "-infinity", "today", "tomorrow", "yesterday", "allballs", "":
			return false
		}
		return true
	},
}

var isoRE = regexp.MustCompile(`^[1-9][0-9]{3}-[0-9]{2}-[0-9]{2}( [0-9]{2}:[0-9]{2}(:[0-9]{2}(\.[0-9]{1,3})?)?)?$`)

func isISODatetime(s string) bool {
	if !isoRE.MatchString(s) {
		return false
	}
	layout := "2006-01-02 15:04:05.999"
	if len(s) == 10 {
		layout = "2006-01-02"
	} else if len(s) == 16 {
		layout = "2006-01-02 15:04"
	}
	_, err := time.Parse(layout, s)
	return err == nil
}

type matcher func(string) bool

func compileMatcher(pat string) (matcher, error) {
	if strings.HasPrefix(pat, "@") {
		var fs []func(string) bool
		for n := range strings.SplitSeq(pat, "|") {
			f := builtinMatchers[strings.TrimPrefix(n, "@")]
			if f == nil {
				return nil, fmt.Errorf("unknown matcher %q", n)
			}
			fs = append(fs, f)
		}
		return func(s string) bool {
			for _, f := range fs {
				if f(s) {
					return true
				}
			}
			return false
		}, nil
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, err
	}
	return re.MatchString, nil
}

func (r *Rule) matches(c *call, infos []argInfo) bool {
	lo, hi, _ := parseArity(r.Arity)
	if len(infos) < lo || (hi >= 0 && len(infos) > hi) {
		return false
	}
	if r.Window != nil && *r.Window != (len(c.window) > 0) {
		return false
	}
	for i, a := range infos {
		spec := r.Rest
		if i < len(r.Args) {
			spec = r.Args[i]
		}
		if !kindMatches(spec, a) {
			return false
		}
	}
	for pos, pat := range r.Match {
		i, _ := strconv.Atoi(pos)
		if i >= len(infos) || infos[i].kind == "expr" || infos[i].kind == "null" {
			continue
		}
		m, _ := compileMatcher(pat)
		if !m(infos[i].lit) {
			return false
		}
	}
	return true
}
