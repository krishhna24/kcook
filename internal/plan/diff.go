package plan

import (
	"fmt"
	"strings"
)

func Diff(a, b Plan) string {
	var out strings.Builder
	if a.Strategy != b.Strategy {
		fmt.Fprintf(&out, "strategy: %s → %s\n", a.Strategy, b.Strategy)
	}
	if a.Summary != b.Summary {
		fmt.Fprintf(&out, "summary: %q → %q\n", a.Summary, b.Summary)
	}
	key := func(u Unit) string { return u.File + " " + u.Symbol }
	inB := map[string]Unit{}
	for _, u := range b.Units {
		inB[key(u)] = u
	}
	inA := map[string]bool{}
	for _, u := range a.Units {
		inA[key(u)] = true
		v, ok := inB[key(u)]
		if !ok {
			fmt.Fprintf(&out, "- %s\n", key(u))
			continue
		}
		if d := unitDiff(u, v); d != "" {
			fmt.Fprintf(&out, "~ %s\n%s", key(u), d)
		}
	}
	for _, u := range b.Units {
		if !inA[key(u)] {
			fmt.Fprintf(&out, "+ %s (%s)\n", key(u), u.Kind)
		}
	}
	return out.String()
}

func unitDiff(a, b Unit) string {
	var out strings.Builder
	field := func(name, x, y string) {
		if x != y {
			fmt.Fprintf(&out, "    %s: %q → %q\n", name, x, y)
		}
	}
	field("kind", string(a.Kind), string(b.Kind))
	field("signature", a.Signature, b.Signature)
	field("description", a.Description, b.Description)
	setDiff(&out, "referenced_symbols", a.ReferencedSymbols, b.ReferencedSymbols)
	setDiff(&out, "guards", a.Guards, b.Guards)
	for i := range max(len(a.Steps), len(b.Steps)) {
		switch {
		case i >= len(a.Steps):
			fmt.Fprintf(&out, "    steps[%d]: + %q\n", i, b.Steps[i])
		case i >= len(b.Steps):
			fmt.Fprintf(&out, "    steps[%d]: - %q\n", i, a.Steps[i])
		default:
			field(fmt.Sprintf("steps[%d]", i), a.Steps[i], b.Steps[i])
		}
	}
	reg := func(r *Registration) string {
		if r == nil {
			return "none"
		}
		return r.Table + ": " + r.Line
	}
	field("registration", reg(a.Registration), reg(b.Registration))
	return out.String()
}

func setDiff(out *strings.Builder, name string, a, b []string) {
	inA, inB := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		inA[x] = true
	}
	for _, x := range b {
		inB[x] = true
	}
	var parts []string
	for _, x := range b {
		if !inA[x] {
			parts = append(parts, "+"+x)
		}
	}
	for _, x := range a {
		if !inB[x] {
			parts = append(parts, "-"+x)
		}
	}
	if len(parts) > 0 {
		fmt.Fprintf(out, "    %s: %s\n", name, strings.Join(parts, " "))
	}
}
