package reforacle

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type Dialect struct {
	Name        string
	BlobLiteral func(hexDigits string) string
	RealLiteral func(lit string) string
	ValuesAlias func(ncols int) string
}

type Plan struct {
	Fn            string   `json:"fn"`
	SQL           string   `json:"sql"`
	RefSQL        string   `json:"ref_sql,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	Tolerance     float64  `json:"tolerance,omitempty"`
	Ordered       bool     `json:"ordered,omitempty"`
	NotComparable string   `json:"not_comparable,omitempty"`
	Calls         []string `json:"calls,omitempty"`
	Allow         []*Allow `json:"-"`
}

func (m *Mapping) Translate(fn, sql string, d Dialect) Plan {
	p := Plan{Fn: fn, SQL: sql}
	nodes, err := parseSQL(sql)
	if err != nil {
		p.NotComparable = "cannot parse statement: " + err.Error()
		return p
	}
	p.Ordered = hasTopLevelOrderBy(nodes)
	walkCalls(nodes, func(c *call) {
		n := strings.ToLower(c.name)
		if !slices.Contains(p.Calls, n) {
			p.Calls = append(p.Calls, n)
		}
	})

	var entries []*FuncMap
	seen := map[*FuncMap]bool{}
	add := func(name string) {
		if f := m.Functions[name]; f != nil && !seen[f] {
			seen[f] = true
			entries = append(entries, f)
		}
	}
	group := m.Groups[strings.ToLower(fn)]
	if group == nil {
		group = []string{strings.ToLower(fn)}
	}
	for _, n := range group {
		add(n)
	}
	for _, n := range p.Calls {
		add(n)
	}
	for _, f := range entries {
		p.Allow = append(p.Allow, f.Allow...)
		if p.Tolerance == 0 && f.Tolerance != 0 {
			p.Tolerance = f.Tolerance
		}
	}

	sqlMode := ""
	for _, f := range entries {
		for _, r := range f.SQLRules {
			if !r.re.MatchString(sql) {
				continue
			}
			if r.NotComparable != "" {
				p.NotComparable = r.NotComparable
				return p
			}
			if sqlMode == "" {
				sqlMode = r.Compare
			}
		}
	}

	t := &translator{m: m, d: d}
	ref := t.seq(nodes)
	if t.nc != "" {
		p.NotComparable = t.nc
		return p
	}
	p.RefSQL = strings.TrimSpace(ref)
	switch {
	case sqlMode != "":
		p.Mode = sqlMode
	case len(t.modes) > 0:
		p.Mode = t.modes[0]
	default:
		for _, n := range group {
			if f := m.Functions[n]; f != nil && f.Compare != "" {
				p.Mode = f.Compare
				break
			}
		}
	}
	if p.Mode == "" {
		p.Mode = ModeValue
	}
	return p
}

type translator struct {
	m     *Mapping
	d     Dialect
	nc    string
	modes []string
}

func (t *translator) fail(format string, args ...any) {
	if t.nc == "" {
		t.nc = fmt.Sprintf(format, args...)
	}
}

var joinWords = map[string]bool{"LEFT": true, "RIGHT": true, "INNER": true, "OUTER": true, "CROSS": true, "NATURAL": true, "FULL": true}

func (t *translator) seq(nodes []node) string {
	var b strings.Builder
	prevSig := -1
	for i, n := range nodes {
		switch {
		case n.tok != nil:
			b.WriteString(t.token(n.tok, nodes, prevSig))
		case n.call != nil:
			b.WriteString(t.call(n.call))
		default:
			b.WriteByte('(')
			b.WriteString(t.seq(n.group))
			b.WriteByte(')')
			if s := sig(n.group); len(s) > 0 && s[0].tok != nil && strings.EqualFold(s[0].tok.text, "VALUES") {
				b.WriteString(t.values(s[1:], nodes[i+1:]))
			}
		}
		if !n.isWS() {
			prevSig = i
		}
	}
	return b.String()
}

func (t *translator) token(tok *token, nodes []node, prevSig int) string {
	switch tok.kind {
	case tBlob:
		if t.d.BlobLiteral != nil {
			return t.d.BlobLiteral(tok.text[2 : len(tok.text)-1])
		}
	case tNumber:
		a := numberArg(tok.text)
		if a.kind != "real" || t.d.RealLiteral == nil {
			return tok.text
		}
		if tok.text == "9223372036854775808" && prevSig >= 0 && nodes[prevSig].tok != nil && nodes[prevSig].tok.text == "-" {
			return tok.text
		}
		return t.d.RealLiteral(tok.text)
	}
	return tok.text
}

func (t *translator) values(rows []node, after []node) string {
	ncols := 0
	var classes []map[string]bool
	for _, r := range rows {
		if r.group == nil {
			continue
		}
		args := splitArgs(r.group)
		if ncols == 0 {
			ncols = len(args)
		}
		for j, a := range args {
			for len(classes) <= j {
				classes = append(classes, map[string]bool{})
			}
			switch k := classifyArg(a).kind; k {
			case "int", "real":
				classes[j]["number"] = true
			case "text", "blob":
				classes[j][k] = true
			}
		}
	}
	for j, c := range classes {
		if len(c) > 1 {
			ks := slices.Sorted(maps.Keys(c))
			t.fail("VALUES column %d mixes storage classes (%s); a reference column has one static type", j+1, strings.Join(ks, ", "))
		}
	}
	if t.d.ValuesAlias == nil || ncols == 0 {
		return ""
	}
	if s := sig(after); len(s) > 0 && s[0].tok != nil {
		switch tk := s[0].tok; tk.kind {
		case tQIdent:
			return ""
		case tIdent:
			u := strings.ToUpper(tk.text)
			if u == "AS" || (!notCalls[u] && !joinWords[u]) {
				return ""
			}
		}
	}
	return t.d.ValuesAlias(ncols)
}

func (t *translator) call(c *call) string {
	name := strings.ToLower(c.name)
	f := t.m.Functions[name]
	if f == nil {
		t.fail("no mapping for function %s()", name)
		return ""
	}
	if f.Status == StatusNotComparable {
		t.fail("%s: %s", name, f.Reason)
		return ""
	}
	infos := make([]argInfo, len(c.args))
	for i, a := range c.args {
		infos[i] = classifyArg(a)
	}
	var rule *Rule
	for i := range f.Rules {
		if f.Rules[i].matches(c, infos) {
			rule = &f.Rules[i]
			break
		}
	}
	if len(f.Rules) > 0 && rule == nil {
		kinds := make([]string, len(infos))
		for i, a := range infos {
			kinds[i] = a.kind
		}
		w := ""
		if len(c.window) > 0 {
			w = " with FILTER/OVER"
		}
		t.fail("no reference form for %s(%s)%s", name, strings.Join(kinds, ", "), w)
		return ""
	}
	if rule != nil && rule.NotComparable != "" {
		t.fail("%s: %s", name, rule.NotComparable)
		return ""
	}
	mode := f.Compare
	if rule != nil && rule.Compare != "" {
		mode = rule.Compare
	}
	if mode != "" {
		t.modes = append(t.modes, mode)
	}

	args := make([]string, len(c.args))
	for i, a := range c.args {
		args[i] = strings.TrimSpace(t.seq(a))
	}
	window := t.seq(c.window)
	if rule == nil || rule.Template == "" {
		return c.name + "(" + strings.Join(args, ", ") + ")" + window
	}
	out, err := t.expand(rule.Template, c, args, infos, window)
	if err != nil {
		t.fail("%s: %v", name, err)
		return ""
	}
	return out
}

func (t *translator) expand(tpl string, c *call, args []string, infos []argInfo, window string) (string, error) {
	var b strings.Builder
	usedOver := false
	for i := 0; i < len(tpl); i++ {
		if tpl[i] != '{' {
			b.WriteByte(tpl[i])
			continue
		}
		j := strings.IndexByte(tpl[i:], '}')
		if j < 0 {
			return "", fmt.Errorf("template %q: unclosed {", tpl)
		}
		ph := tpl[i+1 : i+j]
		i += j
		switch {
		case ph == "*":
			b.WriteString(strings.Join(args, ", "))
		case ph == "name":
			b.WriteString(c.name)
		case ph == "over":
			b.WriteString(window)
			usedOver = true
		case strings.HasPrefix(ph, "rest:"):
			n, err := strconv.Atoi(ph[5:])
			if err != nil || n > len(args) {
				return "", fmt.Errorf("template %q: bad %s", tpl, ph)
			}
			b.WriteString(strings.Join(args[n:], ", "))
		case strings.HasPrefix(ph, "each:"):
			parts := make([]string, len(args))
			for k, a := range args {
				parts[k] = strings.ReplaceAll(ph[5:], "$", a)
			}
			b.WriteString(strings.Join(parts, ", "))
		case strings.HasPrefix(ph, "lit:"):
			pos, tr, _ := strings.Cut(ph[4:], ":")
			n, err := strconv.Atoi(pos)
			if err != nil || n >= len(infos) {
				return "", fmt.Errorf("template %q: bad %s", tpl, ph)
			}
			if infos[n].kind != "text" {
				return "", fmt.Errorf("argument %d must be a text literal", n+1)
			}
			s, err := t.transform(tr, infos[n].lit)
			if err != nil {
				return "", err
			}
			b.WriteString(quoteString(s))
		default:
			n, err := strconv.Atoi(ph)
			if err != nil || n >= len(args) {
				return "", fmt.Errorf("template %q: bad placeholder {%s} for %d args", tpl, ph, len(args))
			}
			b.WriteString(args[n])
		}
	}
	if !usedOver {
		b.WriteString(window)
	}
	return b.String(), nil
}

func (t *translator) transform(name, lit string) (string, error) {
	if name != "strftime" {
		return "", fmt.Errorf("unknown transform %q", name)
	}
	return translateStrftime(t.m.StrftimeSpecs, lit)
}

func translateStrftime(specs map[string]string, f string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			b.WriteByte(f[i])
			continue
		}
		if i+1 >= len(f) {
			return "", errors.New("strftime format ends with %")
		}
		spec := f[i : i+2]
		r, ok := specs[spec]
		if !ok {
			return "", fmt.Errorf("SQLite strftime specifier %s has no reference equivalent", spec)
		}
		b.WriteString(r)
		i++
	}
	return b.String(), nil
}
