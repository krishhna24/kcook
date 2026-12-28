package plan

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/krishhna24/kcook/internal/characterize"
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

type Weights struct {
	Alpha float64 `json:"alpha"`
	Beta  float64 `json:"beta"`
	Gamma float64 `json:"gamma"`
}

var DefaultWeights = Weights{Alpha: 0.4, Beta: 0.4, Gamma: 0.2}

const DefaultThreshold = 0.5

type ScoreOptions struct {
	Weights      Weights
	Threshold    float64
	Externs      map[string]bool
	Masked       []string
	RelativeOnly bool
}

func (o ScoreOptions) withDefaults() ScoreOptions {
	if o.Weights == (Weights{}) {
		o.Weights = DefaultWeights
	}
	if o.Threshold == 0 {
		o.Threshold = DefaultThreshold
	}
	if o.Externs == nil {
		o.Externs = DefaultExterns
	}
	return o
}

var DefaultExterns = setOf("memcpy", "memmove", "memset", "memcmp", "strlen", "strcmp", "strncmp",
	"strchr", "strrchr", "strstr", "strcspn", "strspn", "size_t", "NULL", "va_list", "va_start", "va_end", "va_arg",
	"isspace", "isdigit", "isalpha", "isalnum", "toupper", "tolower", "abs", "fabs", "floor", "ceil", "sqrt",
	"pow", "log", "log10", "exp", "fmod", "assert", "offsetof", "sizeof", "INT_MAX", "INT_MIN")

func setOf(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

type IssueKind string

const (
	IssueUnknownSymbol IssueKind = "unknown_symbol"
	IssueNotVisible    IssueKind = "not_visible"
	IssueMalformedRef  IssueKind = "malformed_ref"
	IssueMissingTarget IssueKind = "missing_target"
	IssueRedefinition  IssueKind = "redefinition"
	IssueBadMacro      IssueKind = "bad_macro"
	IssueBadCallback   IssueKind = "bad_callback"
	IssueBadPath       IssueKind = "bad_path"
	IssueMissingFile   IssueKind = "missing_file"
	IssueUnknownTable  IssueKind = "unknown_table"
	IssueWrongTable    IssueKind = "wrong_table"
)

var v2Kinds = map[IssueKind]bool{IssueBadPath: true, IssueMissingFile: true, IssueUnknownTable: true, IssueWrongTable: true}

type Issue struct {
	Unit   int       `json:"unit"`
	Kind   IssueKind `json:"kind"`
	Name   string    `json:"name"`
	Detail string    `json:"detail,omitempty"`
}

type ScoreCard struct {
	PlanID   string     `json:"plan_id"`
	Strategy StrategyID `json:"strategy"`
	V1       int        `json:"v1_bad_refs"`
	V2       int        `json:"v2_bad_locations"`
	V3       int        `json:"v3_units"`
	N1       float64    `json:"n1"`
	N2       float64    `json:"n2"`
	N3       float64    `json:"n3"`
	R        float64    `json:"r"`
	Penalty  float64    `json:"penalty"`
	Kept     bool       `json:"kept"`
	Rejected string     `json:"rejected,omitempty"`
	Issues   []Issue    `json:"issues"`
}

type facts struct {
	ix     *index.Index
	files  map[string]bool
	tables map[string]map[string]bool
	masked map[string]bool
}

func newFacts(ix *index.Index, regs []engine.Registration, masked []string) facts {
	f := facts{ix: ix, files: map[string]bool{}, tables: map[string]map[string]bool{}, masked: setOf(masked...)}
	for _, file := range ix.Files {
		f.files[file.Path] = true
	}
	for _, s := range ix.Symbols {
		f.files[s.File] = true
	}
	for _, r := range regs {
		if f.tables[r.Table] == nil {
			f.tables[r.Table] = map[string]bool{}
		}
		f.tables[r.Table][r.File] = true
	}
	return f
}

func (f facts) lookup(name string) []index.Symbol {
	if f.masked[name] {
		return nil
	}
	return f.ix.Lookup(name)
}

func (f facts) visible(name, file string) (vis, inIndex bool) {
	for _, s := range f.lookup(name) {
		inIndex = true
		if s.File == file || characterize.IsHeader(s.File) {
			return true, true
		}
	}
	return false, inIndex
}

func (f facts) definedIn(name, file string) bool {
	for _, s := range f.lookup(name) {
		if s.Kind == index.KindProto {
			continue
		}
		if s.File == file || (characterize.IsHeader(s.File) && !s.Static) {
			return true
		}
	}
	return false
}

var refPrefix = regexp.MustCompile(`^(struct|union|enum)\s+`)

func normalizeRef(r string) string {
	r = strings.TrimSpace(r)
	r = refPrefix.ReplaceAllString(r, "")
	r = strings.TrimSuffix(r, "()")
	return strings.TrimSpace(strings.Trim(r, "*&"))
}

var identRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func regIdents(line string) (macro string, args []string) {
	line = strings.TrimSpace(line)
	open := strings.IndexByte(line, '(')
	if open <= 0 {
		return "", nil
	}
	macro = strings.TrimSpace(line[:open])
	return macro, identRE.FindAllString(line[open:], -1)
}

func (f facts) check(p Plan, opts ScoreOptions) []Issue {
	var out []Issue
	add := func(i int, k IssueKind, name, detail string) {
		out = append(out, Issue{Unit: i, Kind: k, Name: name, Detail: detail})
	}

	ownIn := map[string]map[string]bool{}
	ownAnywhere := map[string]bool{}
	for _, u := range p.Units {
		file, _ := cleanPath(u.File)
		if characterize.IsHeader(file) {
			ownAnywhere[u.Symbol] = true
		}
		if ownIn[file] == nil {
			ownIn[file] = map[string]bool{}
		}
		ownIn[file][u.Symbol] = true
	}
	known := func(name, file string) (bool, bool) {
		if ownAnywhere[name] || ownIn[file][name] || opts.Externs[name] || characterize.IsCKeyword(name) {
			return true, true
		}
		return f.visible(name, file)
	}

	for i, u := range p.Units {
		file, ok := cleanPath(u.File)
		switch {
		case !ok:
			add(i, IssueBadPath, u.File, "absolute or outside the repository")
		case !f.files[file]:
			add(i, IssueMissingFile, file, "no such file in the index")
		}

		switch u.Kind {
		case KindModify:
			if !f.hasIn(u.Symbol, file) {
				add(i, IssueMissingTarget, u.Symbol, "not defined in "+file)
			}
		case KindNew:
			if f.definedIn(u.Symbol, file) {
				add(i, IssueRedefinition, u.Symbol, "already defined in "+file+" or a header")
			}
		}

		seen := map[string]bool{}
		for _, raw := range u.ReferencedSymbols {
			name := normalizeRef(raw)
			if seen[name] {
				continue
			}
			seen[name] = true
			if !cIdent.MatchString(name) {
				add(i, IssueMalformedRef, raw, "not a C identifier")
				continue
			}
			vis, exists := known(name, file)
			switch {
			case vis:
			case exists:
				add(i, IssueNotVisible, name, "defined only in another translation unit")
			default:
				add(i, IssueUnknownSymbol, name, "not in the index")
			}
		}

		if r := u.Registration; r != nil {
			files, ok := f.tables[r.Table]
			switch {
			case !ok:
				add(i, IssueUnknownTable, r.Table, "no FuncDef table of that name")
			case !files[file]:
				add(i, IssueWrongTable, r.Table, "the table is in "+strings.Join(slices.Sorted(maps.Keys(files)), ", "))
			}
			macro, args := regIdents(r.Line)
			if macro == "" || !cIdent.MatchString(macro) {
				add(i, IssueBadMacro, r.Line, "the row is not a macro call")
			} else if vis, _ := known(macro, file); !vis {
				add(i, IssueBadMacro, macro, "macro not visible from "+file)
			}
			if !slices.Contains(args, u.Symbol) {
				add(i, IssueBadCallback, u.Symbol, "the registration row does not name it")
			}
		}
	}
	return out
}

func (f facts) hasIn(name, file string) bool {
	for _, s := range f.lookup(name) {
		if s.File == file && s.Kind != index.KindProto {
			return true
		}
	}
	return false
}

func Score(ix *index.Index, regs []engine.Registration, plans []Plan, opts ScoreOptions) []ScoreCard {
	opts = opts.withDefaults()
	f := newFacts(ix, regs, opts.Masked)
	out := make([]ScoreCard, len(plans))
	v := make([][3]int, len(plans))
	for k, p := range plans {
		issues := f.check(p, opts)
		s := ScoreCard{PlanID: p.ID(), Strategy: p.Strategy, V3: len(p.Units), Issues: issues}
		for _, is := range issues {
			if v2Kinds[is.Kind] {
				s.V2++
			} else {
				s.V1++
			}
		}
		if s.Issues == nil {
			s.Issues = []Issue{}
		}
		v[k] = [3]int{s.V1, s.V2, s.V3}
		out[k] = s
	}
	for d := range 3 {
		lo, hi := minMax(v, d)
		for k := range out {
			n := 1.0
			if hi > lo {
				n = 1 - float64(v[k][d]-lo)/float64(hi-lo)
			}
			switch d {
			case 0:
				out[k].N1 = n
			case 1:
				out[k].N2 = n
			case 2:
				out[k].N3 = n
			}
		}
	}
	w := opts.Weights
	for k := range out {
		s := &out[k]
		s.R = w.Alpha*s.N1 + w.Beta*s.N2 + w.Gamma*s.N3
		s.Penalty = (w.Alpha + w.Beta + w.Gamma) - s.R
		if !opts.RelativeOnly {
			s.Rejected = rejection(*s)
		}
		s.Kept = s.Rejected == "" && (opts.Threshold < 0 || s.R >= opts.Threshold)
	}
	return out
}

func rejection(s ScoreCard) string {
	if s.V1 == 0 && s.V2 == 0 {
		return ""
	}
	var parts []string
	for i, is := range s.Issues {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("+%d more", len(s.Issues)-3))
			break
		}
		parts = append(parts, fmt.Sprintf("unit %d %s %s", is.Unit+1, is.Kind, is.Name))
	}
	return fmt.Sprintf("v1=%d wrong references, v2=%d wrong locations (%s)", s.V1, s.V2, strings.Join(parts, "; "))
}

func Rejections(scores []ScoreCard) []string {
	var out []string
	for _, s := range scores {
		if s.Rejected != "" {
			out = append(out, string(s.Strategy)+": "+s.Rejected)
		}
	}
	return out
}

func minMax(v [][3]int, d int) (lo, hi int) {
	for k, x := range v {
		if k == 0 || x[d] < lo {
			lo = x[d]
		}
		if k == 0 || x[d] > hi {
			hi = x[d]
		}
	}
	return lo, hi
}

func Best(scores []ScoreCard) int {
	best := -1
	for k, s := range scores {
		if !s.Kept {
			continue
		}
		if best < 0 || better(s, scores[best]) {
			best = k
		}
	}
	return best
}

func better(a, b ScoreCard) bool {
	if a.R != b.R {
		return a.R > b.R
	}
	if a.V1+a.V2 != b.V1+b.V2 {
		return a.V1+a.V2 < b.V1+b.V2
	}
	return a.V3 < b.V3
}

func Clean(p Plan, s ScoreCard) Plan {
	dropUnit := map[int]bool{}
	dropRef := map[int]map[string]bool{}
	for _, is := range s.Issues {
		switch is.Kind {
		case IssueBadPath, IssueMissingFile, IssueMissingTarget:
			dropUnit[is.Unit] = true
		case IssueUnknownSymbol, IssueNotVisible, IssueMalformedRef:
			if dropRef[is.Unit] == nil {
				dropRef[is.Unit] = map[string]bool{}
			}
			dropRef[is.Unit][is.Name] = true
		}
	}
	out := Plan{Strategy: p.Strategy, Summary: p.Summary, Meta: p.Meta}
	for i, u := range p.Units {
		if dropUnit[i] {
			continue
		}
		var refs []string
		for _, r := range u.ReferencedSymbols {
			if !dropRef[i][r] && !dropRef[i][normalizeRef(r)] {
				refs = append(refs, r)
			}
		}
		if refs == nil {
			refs = []string{}
		}
		u.ReferencedSymbols = refs
		out.Units = append(out.Units, u)
	}
	return out
}

type LogRecord struct {
	Time          string     `json:"time"`
	Task          string     `json:"task"`
	PlanID        string     `json:"plan_id"`
	Strategy      StrategyID `json:"strategy"`
	V1            int        `json:"v1_bad_refs"`
	V2            int        `json:"v2_bad_locations"`
	V3            int        `json:"v3_units"`
	R             float64    `json:"r"`
	Penalty       float64    `json:"penalty"`
	Kept          bool       `json:"kept"`
	Rejected      string     `json:"rejected,omitempty"`
	Best          bool       `json:"best"`
	Candidates    int        `json:"candidates"`
	Weights       Weights    `json:"weights"`
	Threshold     float64    `json:"threshold"`
	Model         string     `json:"model,omitempty"`
	PromptVersion string     `json:"prompt_version,omitempty"`
	TemplateHash  string     `json:"template_hash,omitempty"`
	PromptHash    string     `json:"prompt_hash,omitempty"`
	CassetteKey   string     `json:"cassette_key,omitempty"`
	Outcome       string     `json:"outcome,omitempty"`
}

func LogRecords(task string, plans []Plan, scores []ScoreCard, opts ScoreOptions, now time.Time) []LogRecord {
	opts = opts.withDefaults()
	best := Best(scores)
	out := make([]LogRecord, len(scores))
	for k, s := range scores {
		r := LogRecord{
			Time: now.UTC().Format(time.RFC3339), Task: task, PlanID: s.PlanID, Strategy: s.Strategy,
			V1: s.V1, V2: s.V2, V3: s.V3, R: s.R, Penalty: s.Penalty, Kept: s.Kept, Rejected: s.Rejected, Best: k == best,
			Candidates: len(scores), Weights: opts.Weights, Threshold: opts.Threshold,
		}
		if k < len(plans) && plans[k].Meta != nil {
			m := plans[k].Meta
			r.Model, r.PromptVersion, r.TemplateHash, r.PromptHash, r.CassetteKey = m.Model, m.PromptVersion, m.TemplateHash, m.PromptHash, m.CassetteKey
		}
		out[k] = r
	}
	return out
}

func Summary(scores []ScoreCard) string {
	order := make([]int, len(scores))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return better(scores[order[a]], scores[order[b]]) })
	var b strings.Builder
	b.WriteString("| # | strategy | plan | v1 refs | v2 locations | v3 units | R (higher is better) | kept |\n|---|---|---|---|---|---|---|---|\n")
	for _, k := range order {
		s := scores[k]
		kept := "yes"
		switch {
		case s.Rejected != "":
			kept = "rejected (v1/v2 > 0)"
		case !s.Kept:
			kept = "discarded (R below threshold)"
		}
		fmt.Fprintf(&b, "| %d | %s | %s | %d | %d | %d | %.3f | %s |\n", k+1, s.Strategy, s.PlanID, s.V1, s.V2, s.V3, s.R, kept)
	}
	return b.String()
}
