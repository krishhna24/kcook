package reforacle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type Kind string

const (
	Agree         Kind = "agree"
	Disagree      Kind = "disagree"
	NotComparable Kind = "not_comparable"
	Error         Kind = "error"
)

type Verdict struct {
	Kind    Kind     `json:"kind"`
	Fn      string   `json:"fn"`
	SQL     string   `json:"sql"`
	RefSQL  string   `json:"ref_sql,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	SQLite  string   `json:"sqlite,omitempty"`
	Ref     string   `json:"ref,omitempty"`
	Details string   `json:"details,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	Allowed *Allow   `json:"allowed,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

func (v Verdict) Unexplained() bool { return v.Kind == Disagree && v.Allowed == nil }

type Oracle struct {
	SQLite  SQLiteRunner
	Ref     Engine
	Mapping *Mapping
}

func (o *Oracle) Compare(ctx context.Context, fn, sql string) Verdict {
	p := o.Mapping.Translate(fn, sql, o.Ref.Dialect())
	if p.NotComparable != "" {
		return Verdict{Kind: NotComparable, Fn: fn, SQL: sql, Reason: p.NotComparable}
	}
	sRows, sErr := o.SQLite.Query(ctx, sql)
	if sErr != nil && !isSQLError(sErr) {
		return Verdict{Kind: Error, Fn: fn, SQL: sql, RefSQL: p.RefSQL, Details: "sqlite: " + sErr.Error()}
	}
	rRows, rErr := o.Ref.Query(ctx, p.RefSQL)
	if rErr != nil && !isSQLError(rErr) {
		return Verdict{Kind: Error, Fn: fn, SQL: sql, RefSQL: p.RefSQL, Details: o.Ref.Name() + ": " + rErr.Error()}
	}
	return Judge(p, sRows, sErr, rRows, rErr)
}

func isSQLError(err error) bool {
	_, ok := errors.AsType[*SQLError](err)
	return ok
}

func Outcome(rows []Value, err error) string {
	if err != nil {
		if se, ok := errors.AsType[*SQLError](err); ok {
			if se.Class != "" {
				return "error:" + se.Class + " Error: " + se.Msg
			}
			return "error:" + se.Msg
		}
		return "error:" + err.Error()
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.String()
	}
	return strings.Join(parts, ", ")
}

func Judge(p Plan, sRows []Value, sErr error, rRows []Value, rErr error) Verdict {
	v := Verdict{
		Fn: p.Fn, SQL: p.SQL, RefSQL: p.RefSQL, Mode: p.Mode,
		SQLite: Outcome(sRows, sErr), Ref: Outcome(rRows, rErr),
	}
	switch {
	case sErr != nil && rErr != nil:
		v.Kind = Agree
		v.Notes = []string{"both raised an error"}
		return v
	case sErr != nil:
		v.Kind, v.Details = Disagree, "SQLite raised an error; the reference returned rows"
	case rErr != nil:
		v.Kind, v.Details = Disagree, "the reference raised an error; SQLite returned rows"
		if se, ok := errors.AsType[*SQLError](rErr); ok && se.Static() {
			v.Details = "the reference rejected the translated statement (" + se.Class + " Error): likely a mapping gap"
		}
	default:
		ok, notes, details := equalRows(sRows, rRows, p.Mode, p.Tolerance, p.Ordered)
		if ok {
			v.Kind, v.Notes = Agree, notes
			return v
		}
		v.Kind, v.Details = Disagree, details
	}
	for _, a := range p.Allow {
		if a.applies(p.SQL, v.SQLite, v.Ref) {
			v.Allowed = a
			break
		}
	}
	return v
}

func equalRows(a, b []Value, mode string, tol float64, ordered bool) (bool, []string, string) {
	if len(a) != len(b) {
		return false, nil, fmt.Sprintf("SQLite returned %d rows, the reference %d", len(a), len(b))
	}
	var notes []string
	addNote := func(n string) {
		if n != "" && !slices.Contains(notes, n) {
			notes = append(notes, n)
		}
	}
	firstBad := -1
	for i := range a {
		ok, n := equalValues(a[i], b[i], mode, tol)
		if !ok {
			firstBad = i
			break
		}
		addNote(n)
	}
	if firstBad < 0 {
		return true, notes, ""
	}
	if !ordered && len(a) > 1 {
		used := make([]bool, len(b))
		notes = []string{"unordered rows"}
		all := true
	outer:
		for i := range a {
			for j := range b {
				if used[j] {
					continue
				}
				if ok, n := equalValues(a[i], b[j], mode, tol); ok {
					used[j] = true
					addNote(n)
					continue outer
				}
			}
			all = false
			break
		}
		if all {
			return true, notes, ""
		}
	}
	return false, nil, fmt.Sprintf("row %d: SQLite %s (%s), reference %s (%s)", firstBad+1,
		a[firstBad].String(), a[firstBad].Class, b[firstBad].String(), refType(b[firstBad]))
}

func refType(v Value) string {
	if v.Type != "" {
		return v.Type
	}
	return v.Class.String()
}

func (a *Allow) applies(sql, sqlite, ref string) bool {
	if a.re != nil && !a.re.MatchString(sql) {
		return false
	}
	return outcomeMatches(a.SQLite, sqlite) && outcomeMatches(a.Ref, ref)
}

func outcomeMatches(pats []string, outcome string) bool {
	if len(pats) == 0 {
		return true
	}
	for _, p := range pats {
		switch {
		case p == "*":
			return true
		case strings.HasPrefix(p, "error:"):
			if strings.HasPrefix(outcome, "error:") && strings.Contains(outcome, strings.TrimPrefix(p, "error:")) {
				return true
			}
		case p == outcome:
			return true
		}
	}
	return false
}
