package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/engine/sqlite"
	"github.com/krishhna24/kcook/internal/index"
	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/synth"
	"github.com/krishhna24/kcook/internal/validate"
)

func SpecFromTask(t characterize.Task) synth.Spec {
	req := t.Request()
	sp := synth.Spec{
		Name: req.Name, Category: string(req.Category), Signature: req.Signature.String(req.Name),
		NArgs: req.NArgs, Returns: string(req.Signature.Returns), Description: req.Description,
		Macro: req.Hints.Macro, Table: req.Hints.Table,
	}
	for _, a := range req.Signature.Args {
		sp.ArgTypes = append(sp.ArgTypes, string(a.Type))
	}
	for _, e := range req.Examples {
		sp.Examples = append(sp.Examples, synth.Example{SQL: e.SQL, Expected: e.Expected, Null: e.Null})
	}
	return sp
}

func CasesFromSpec(sp synth.Spec) []validate.SQLCase {
	var out []validate.SQLCase
	for i, e := range sp.Examples {
		want := e.Expected
		if e.Null {
			want = "NULL"
		}
		sql := strings.TrimSpace(e.SQL)
		if !strings.HasSuffix(sql, ";") {
			sql += ";"
		}
		out = append(out, validate.SQLCase{Name: fmt.Sprintf("example %d", i+1), SQL: sql, Want: want})
	}
	return out
}

type CharacterizeAdapter struct {
	Index         *index.Index
	Registrations []engine.Registration
	Source        characterize.Source
	Request       characterize.Request
	Options       characterize.Options
	Last          *characterize.Report
}

func (a *CharacterizeAdapter) Characterize(ctx context.Context, sp synth.Spec) (*synth.Brief, error) {
	req := a.Request
	if req.Name == "" {
		req = requestOf(sp)
	}
	rep, err := characterize.Characterize(ctx, characterize.Input{
		Request: req, Index: a.Index,
		Registrations: a.Registrations, Source: a.Source, Options: a.Options,
	})
	if err != nil {
		return nil, err
	}
	a.Last = rep
	return a.brief(sp, rep), nil
}

func (a *CharacterizeAdapter) brief(sp synth.Spec, rep *characterize.Report) *synth.Brief {
	b := &synth.Brief{Spec: sp, RegistrationGuards: rep.Context.Guards.Registration, CallbackGuards: rep.Context.Guards.Callback}
	const withSource = 2
	for i, rf := range rep.Related {
		reg := rf.Registration
		s := synth.Sibling{
			SQLName: rf.SQLName, Callback: reg.Primary(), File: reg.File, Line: reg.Line,
			Macro: reg.Macro, Table: reg.Table, Score: rf.Score,
		}
		if row, err := a.Source.Lines(reg.File, reg.Line, reg.Line); err == nil {
			s.Registration = strings.TrimSpace(row)
		}
		if i < withSource {
			role := "xFunc"
			if _, ok := rf.Callbacks[role]; !ok {
				role = "xStep"
			}
			if id, ok := rf.Callbacks[role]; ok {
				if sym, ok := a.Index.Symbol(id); ok {
					s.Source, _ = characterize.SymbolText(a.Source, sym)
				}
			}
		}
		b.Siblings = append(b.Siblings, s)
	}
	for _, t := range rep.Templates {
		b.Templates = append(b.Templates, synth.Template{Lines: t.Lines, Support: t.Support})
	}
	for _, it := range rep.Context.Items {
		b.Decls = append(b.Decls, synth.Decl{
			ID: string(it.Symbol.ID), Name: it.Symbol.Name, Kind: string(it.Symbol.Kind),
			File: it.Symbol.File, Text: it.Decl,
		})
	}
	if len(rep.Context.TargetFiles) > 0 {
		b.TargetFile = rep.Context.TargetFiles[0].Path
	} else if len(b.Siblings) > 0 {
		b.TargetFile = b.Siblings[0].File
	}
	return b
}

type FallbackCharacterizer struct {
	Index         *index.Index
	Registrations []engine.Registration
	Source        characterize.Source
	Exclude       []string
}

func (f *FallbackCharacterizer) Characterize(_ context.Context, sp synth.Spec) (*synth.Brief, error) {
	excl := map[string]bool{}
	for _, e := range f.Exclude {
		excl[e] = true
	}
	nargs := map[int]bool{}
	for _, n := range sp.NArgs {
		nargs[n] = true
	}
	type cand struct {
		reg   engine.Registration
		score int
	}
	var cands []cand
	seen := map[string]bool{}
	for _, r := range f.Registrations {
		cb := r.Primary()
		if cb == "" || excl[cb] || r.SQLName == sp.Name || seen[cb] || string(characterize.CategoryOf(r)) != sp.Category {
			continue
		}
		seen[cb] = true
		s := 0
		if sp.Macro != "" && r.Macro == sp.Macro {
			s += 3
		}
		if sp.Table != "" && r.Table == sp.Table {
			s += 2
		}
		if r.NArgOK && nargs[r.NArg] {
			s++
		}
		cands = append(cands, cand{r, s})
	}
	slices.SortStableFunc(cands, func(a, b cand) int {
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.reg.File, b.reg.File), cmp.Compare(a.reg.Line, b.reg.Line))
	})
	b := &synth.Brief{Spec: sp}
	declSeen := map[string]bool{}
	for _, c := range cands[:min(4, len(cands))] {
		r := c.reg
		s := synth.Sibling{SQLName: r.SQLName, Callback: r.Primary(), File: r.File, Line: r.Line, Macro: r.Macro, Table: r.Table, Score: c.score}
		if row, err := f.Source.Lines(r.File, r.Line, r.Line); err == nil {
			s.Registration = strings.TrimSpace(row)
		}
		if sym, ok := f.definition(s.Callback, r.File); ok {
			s.Source, _ = characterize.SymbolText(f.Source, sym)
			for _, d := range f.declsIn(s.Source, r.File) {
				if !declSeen[d.Name] {
					declSeen[d.Name] = true
					b.Decls = append(b.Decls, d)
				}
			}
		}
		b.Siblings = append(b.Siblings, s)
	}
	if len(b.Siblings) == 0 {
		return nil, fmt.Errorf("agent: no registered %s function to learn from", sp.Category)
	}
	b.TargetFile = b.Siblings[0].File
	return b, nil
}

func (f *FallbackCharacterizer) definition(name, file string) (index.Symbol, bool) {
	var best index.Symbol
	found := false
	for _, s := range f.Index.Lookup(name) {
		if s.Kind != index.KindFunc {
			continue
		}
		if s.File == file {
			return s, true
		}
		if !found {
			best, found = s, true
		}
	}
	return best, found
}

var identRE = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\b`)

func (f *FallbackCharacterizer) declsIn(body, file string) []synth.Decl {
	d := &IndexDeclarations{Index: f.Index, Source: f.Source, PreferFile: file}
	var out []synth.Decl
	seen := map[string]bool{}
	for _, id := range identRE.FindAllString(body, -1) {
		if seen[id] || characterize.IsCKeyword(id) {
			continue
		}
		seen[id] = true
		if ds := d.Lookup(id); len(ds) > 0 {
			out = append(out, ds[0])
		}
	}
	return out
}

type AutoCharacterizer struct {
	Primary, Fallback Characterizer
	Note              func(string)
}

func (a *AutoCharacterizer) Characterize(ctx context.Context, sp synth.Spec) (*synth.Brief, error) {
	b, err := a.Primary.Characterize(ctx, sp)
	if err == nil || a.Fallback == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, llm.ErrBudgetExceeded) {
		return b, err
	}
	if a.Note != nil {
		a.Note("characterize: M2 failed (" + oneLine(err.Error(), 300) + "); using the registration-based fallback")
	}
	return a.Fallback.Characterize(ctx, sp)
}

type SingleUnitPlanner struct{}

func (SingleUnitPlanner) Plan(_ context.Context, in PlanInput) (*Plan, error) {
	b, sp := in.Brief, in.Spec
	var sibs []synth.Sibling
	for _, s := range b.Siblings {
		if b.TargetFile == "" || s.File == b.TargetFile {
			sibs = append(sibs, s)
		}
	}
	if len(sibs) == 0 {
		return nil, fmt.Errorf("agent: no sibling in target file %q to anchor on", b.TargetFile)
	}
	round := 0
	if in.Replan != nil {
		round = in.Replan.Round
	}
	anchor := sibs[round%len(sibs)]
	cb := sp.Name + "Func"
	nargs := sp.NArgs
	if len(nargs) == 0 {
		nargs = []int{-1}
	}
	row := registrationRow(anchor.Registration, sp.Name, nargs[0], cb)
	table := sp.Table
	if table == "" {
		table = anchor.Table
	}
	u := synth.Unit{
		ID: "u1", File: anchor.File, Callback: cb, SQLName: sp.Name,
		Signature:    "static void " + cb + "(sqlite3_context *context, int argc, sqlite3_value **argv)",
		Registration: row, Anchor: anchor.Callback, Table: table,
		Steps: []string{
			"check argument types and NULLs as the related functions do",
			"compute the result", "return it with the matching sqlite3_result_* call",
		},
	}
	if len(nargs) > 1 {
		u.Steps = append(u.Steps, fmt.Sprintf("register one row per arity %v (send the first row; kcook registers %d)", nargs, nargs[0]))
	}
	p := &Plan{
		Units: []synth.Unit{u}, Strategy: "anchor:" + anchor.Callback,
		Rationale: fmt.Sprintf("one unit in %s next to %s (%s), registered in %s", anchor.File, anchor.Callback, anchor.SQLName, table),
	}
	if in.Replan != nil {
		p.Rationale += fmt.Sprintf("; re-plan %d after: %s", round, oneLine(in.Replan.Summary, 200))
	}
	return p, nil
}

func registrationRow(sibling, name string, nArg int, callback string) string {
	macro, args, ok := synth.ParseRow(sibling)
	if !ok || len(args) < 2 {
		return fmt.Sprintf("FUNCTION(%s, %d, 0, 0, %s ),", name, nArg, callback)
	}
	if i := callbackArg(macro); i >= 0 && i < len(args) {
		args[i] = callback
	}
	args[0], args[1] = name, strconv.Itoa(nArg)
	return macro + "(" + strings.Join(args, ", ") + "),"
}

func callbackArg(macro string) int {
	switch macro {
	case "FUNCTION", "VFUNCTION", "SFUNCTION", "DFUNCTION", "PURE_DATE", "STR_FUNCTION", "FUNCTION2", "WAGGREGATE":
		return 4
	case "MFUNCTION":
		return 3
	case "INTERNAL_FUNCTION":
		return 2
	case "JFUNCTION":
		return 7
	}
	return -1
}

type PipelineValidator struct{ Pipeline *validate.Pipeline }

func (v PipelineValidator) Validate(ctx context.Context, in ValidationInput) (validate.Report, error) {
	return v.Pipeline.Run(ctx, validate.Input{
		WS:   engine.Workspace{Src: in.Workspace.Root, Build: in.BuildDir},
		Base: in.Base, Changed: in.Changed, Cases: in.Cases, Functions: in.Functions,
	}), nil
}

func SQLiteShape(row string) (engine.FunctionShape, bool) {
	macro, args, ok := synth.ParseRow(row)
	if !ok || len(args) < 2 {
		return engine.FunctionShape{}, false
	}
	r := engine.Registration{SQLName: args[0], Macro: macro, Callbacks: map[string]string{}}
	if n, err := strconv.Atoi(args[1]); err == nil {
		r.NArg, r.NArgOK = n, true
	}
	if macro == "WAGGREGATE" && len(args) >= 8 {
		r.Callbacks["xStep"], r.Callbacks["xFinal"], r.Callbacks["xValue"], r.Callbacks["xInverse"] = args[4], args[5], args[6], args[7]
	} else if i := callbackArg(macro); i >= 0 && i < len(args) {
		r.Callbacks["xFunc"] = args[i]
	}
	return sqlite.Shape(r), true
}

type IndexDeclarations struct {
	Index      *index.Index
	Source     characterize.Source
	PreferFile string
	names      []string
}

func (d *IndexDeclarations) Lookup(name string) []synth.Decl {
	syms := d.Index.Lookup(name)
	slices.SortStableFunc(syms, func(a, b index.Symbol) int {
		return cmp.Or(cmp.Compare(declRank(a, d.PreferFile), declRank(b, d.PreferFile)),
			strings.Compare(a.File, b.File), cmp.Compare(a.StartLine, b.StartLine))
	})
	var out []synth.Decl
	for _, s := range syms {
		if s.Static && d.PreferFile != "" && s.File != d.PreferFile {
			continue
		}
		text := ""
		switch s.Kind {
		case index.KindFunc, index.KindProto:
			if s.Signature != "" {
				text = s.Signature + ";"
			}
		default:
			if d.Source != nil {
				end := min(s.EndLine, s.StartLine+11)
				text, _ = d.Source.Lines(s.File, s.StartLine, end)
			}
		}
		if text == "" {
			continue
		}
		out = append(out, synth.Decl{
			ID: string(s.ID), Name: s.Name, Kind: string(s.Kind), File: s.File,
			Text: "/* " + s.File + " */ " + text,
		})
		if len(out) == 2 {
			break
		}
	}
	return out
}

func declRank(s index.Symbol, prefer string) int {
	r := 2
	switch s.Kind {
	case index.KindProto, index.KindMacro, index.KindTypedef, index.KindStruct:
		r = 1
	}
	if prefer != "" && s.File == prefer {
		r = 0
	}
	return r
}

func (d *IndexDeclarations) Similar(name string, n int) []string {
	if d.names == nil {
		seen := map[string]bool{}
		for _, s := range d.Index.Symbols {
			if !seen[s.Name] {
				seen[s.Name] = true
				d.names = append(d.names, s.Name)
			}
		}
		slices.Sort(d.names)
	}
	type sc struct {
		name string
		dist int
	}
	limit := max(1, len(name)/3)
	var hits []sc
	for _, c := range d.names {
		if c == name || abs(len(c)-len(name)) > limit {
			continue
		}
		if dist := editDistance(name, c, limit); dist <= limit {
			hits = append(hits, sc{c, dist})
		}
	}
	slices.SortStableFunc(hits, func(a, b sc) int { return cmp.Compare(a.dist, b.dist) })
	var out []string
	for _, h := range hits[:min(n, len(hits))] {
		out = append(out, h.name)
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func editDistance(a, b string, limit int) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		best := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			best = min(best, cur[j])
		}
		if best > limit {
			return limit + 1
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
