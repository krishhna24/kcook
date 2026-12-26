package characterize

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/krishhna24/kcook/internal/index"
)

func ShapeKey(rf RelatedFunction) string {
	reg := rf.Registration
	kind := "scalar"
	switch {
	case strings.HasPrefix(reg.Macro, "WINDOWFUNC"):
		kind = "window"
	case reg.Callbacks["xStep"] != "":
		kind = "aggregate"
		if inv := reg.Callbacks["xInverse"]; inv != "" && inv != "0" {
			kind = "aggregate+inverse"
		}
	}
	if len(rf.NArgs) == 0 {
		return kind + "/?"
	}
	parts := make([]string, 0, len(rf.NArgs))
	for _, n := range rf.NArgs {
		if n < 0 {
			return kind + "/variadic"
		}
		parts = append(parts, strconv.Itoa(n))
	}
	return kind + "/" + strings.Join(parts, ",")
}

func diversify(ranked []RelatedFunction, limit int) []RelatedFunction {
	if len(ranked) <= limit {
		return ranked
	}
	taken := make([]bool, len(ranked))
	seen := map[string]bool{}
	n := 0
	for i, rf := range ranked {
		if n == limit {
			break
		}
		if k := ShapeKey(rf); !seen[k] {
			seen[k] = true
			taken[i] = true
			n++
		}
	}
	for i := range ranked {
		if n == limit {
			break
		}
		if !taken[i] {
			taken[i] = true
			n++
		}
	}
	out := make([]RelatedFunction, 0, limit)
	for i, rf := range ranked {
		if taken[i] {
			out = append(out, rf)
		}
	}
	return out
}

type Prediction struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

var (
	reNullLit = regexp.MustCompile(`(?i)\bNULL\b`)
	reBlobLit = regexp.MustCompile(`(?i)\bx'[0-9a-f]*'`)
	reTextLit = regexp.MustCompile(`'(?:[^']|'')*'`)
	reRealLit = regexp.MustCompile(`(?:^|[^\w.'])-?\d+\.\d+(?:e[+-]?\d+)?\b`)
	reIntLit  = regexp.MustCompile(`(?:^|[(,\s])-?\d+\b`)

	reIntValue  = regexp.MustCompile(`^-?\d+$`)
	reRealValue = regexp.MustCompile(`^-?\d*\.\d+(e[+-]?\d+)?$|^-?\d+e[+-]?\d+$`)
)

func PredictCallees(req Request, related []RelatedFunction) []Prediction {
	seen := map[string]bool{}
	var out []Prediction
	add := func(why string, names ...string) {
		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				out = append(out, Prediction{n, why})
			}
		}
	}
	add("every callback", "sqlite3_context", "sqlite3_value")

	types := map[SQLType]bool{}
	for _, a := range req.Signature.Args {
		if a.Type != "" {
			types[a.Type] = true
		}
	}
	hasNull := false
	resultTypes := map[SQLType]bool{}
	if req.Signature.Returns != "" && req.Signature.Returns != TypeAny {
		resultTypes[req.Signature.Returns] = true
	}
	for _, ex := range req.Examples {
		args := ex.SQL
		if i := strings.Index(args, "("); i >= 0 {
			args = args[i:]
		}
		if reNullLit.MatchString(args) || ex.Null || strings.EqualFold(ex.Expected, "NULL") {
			hasNull = true
		}
		if len(req.Signature.Args) == 0 || types[TypeAny] {
			for t, re := range map[SQLType]*regexp.Regexp{TypeBlob: reBlobLit, TypeText: reTextLit, TypeReal: reRealLit, TypeInteger: reIntLit} {
				if re.MatchString(args) {
					types[t] = true
				}
			}
		}
		if req.Signature.Returns == "" || req.Signature.Returns == TypeAny {
			if t := literalType(ex.Expected); t != "" && !ex.Null {
				resultTypes[t] = true
			}
		}
	}
	for _, t := range []SQLType{TypeText, TypeBlob, TypeInteger, TypeReal, TypeNumeric, TypeAny} {
		if !types[t] {
			continue
		}
		why := "argument type " + string(t)
		switch t {
		case TypeText:
			add(why, "sqlite3_value_text", "sqlite3_value_bytes")
		case TypeBlob:
			add(why, "sqlite3_value_blob", "sqlite3_value_bytes", "SQLITE_BLOB")
		case TypeInteger:
			add(why, "sqlite3_value_int", "sqlite3_value_int64")
		case TypeReal:
			add(why, "sqlite3_value_double")
		default:
			add(why, "sqlite3_value_type", "sqlite3_value_numeric_type")
		}
	}
	if hasNull {
		add("NULL in the examples", "sqlite3_value_type", "SQLITE_NULL")
	}
	for _, t := range []SQLType{TypeInteger, TypeReal, TypeText, TypeBlob, TypeNull} {
		if !resultTypes[t] {
			continue
		}
		why := "returns " + string(t)
		switch t {
		case TypeInteger:
			add(why, "sqlite3_result_int", "sqlite3_result_int64")
		case TypeReal:
			add(why, "sqlite3_result_double")
		case TypeText:
			add(why, "sqlite3_result_text", "SQLITE_TRANSIENT")
		case TypeBlob:
			add(why, "sqlite3_result_blob")
		case TypeNull:
			add(why, "sqlite3_result_null")
		}
	}
	if req.Category == Aggregate || req.Category == Window {
		add(string(req.Category)+" state", "sqlite3_aggregate_context")
	}
	if req.Hints.Macro != "" {
		add("registration macro (hint)", req.Hints.Macro)
	} else {
		var macros []string
		for _, rf := range related {
			macros = append(macros, rf.Registration.Macro)
		}
		sort.Strings(macros)
		add("registration macro of a related row", macros...)
	}
	add("registration row type", "FuncDef")
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func literalType(v string) SQLType {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return ""
	case reIntValue.MatchString(v):
		return TypeInteger
	case reRealValue.MatchString(strings.ToLower(v)):
		return TypeReal
	}
	return TypeText
}

func addPredicted(ix *index.Index, src Source, req Request, related []RelatedFunction, items []ContextItem, bodies map[string]bool) ([]ContextItem, error) {
	byName := map[string][]int{}
	for i, it := range items {
		byName[it.Symbol.Name] = append(byName[it.Symbol.Name], i)
	}
	file := ""
	if tf := RankTargetFiles(related); len(tf) > 0 {
		file = tf[0].Path
	}
	for _, p := range PredictCallees(req, related) {
		if req.Masked(p.Name) {
			continue
		}
		if idx, ok := byName[p.Name]; ok {
			for _, i := range idx {
				items[i].Predicted = true
			}
			continue
		}
		sym, ok := visibleDecl(ix, p.Name, file)
		if !ok {
			continue
		}
		it, err := newItem(src, sym, bodies[sym.Name])
		if err != nil {
			return nil, err
		}
		it.Dist, it.UsedBy, it.Predicted = 1, []string{}, true
		items = append(items, it)
	}
	return items, nil
}

func visibleDecl(ix *index.Index, name, file string) (index.Symbol, bool) {
	rank := func(s index.Symbol) int {
		visible := s.File == file || IsHeader(s.File)
		switch {
		case (s.Kind == index.KindFunc || s.Kind == index.KindGlobal) && s.File == file:
			return 0
		case (s.Kind == index.KindFunc || s.Kind == index.KindGlobal) && !s.Static && !strings.HasPrefix(s.File, "ext/"):
			return 1
		case (s.Kind == index.KindTypedef || s.Kind == index.KindStruct) && visible:
			return 2
		case s.Kind == index.KindMacro && visible:
			return 3
		case s.Kind == index.KindProto && visible:
			return 4
		}
		return -1
	}
	var best index.Symbol
	bestRank := -1
	for _, s := range ix.Lookup(name) {
		r := rank(s)
		if r < 0 {
			continue
		}
		if bestRank < 0 || r < bestRank || (r == bestRank && (s.File < best.File || (s.File == best.File && s.StartLine < best.StartLine))) {
			best, bestRank = s, r
		}
	}
	return best, bestRank >= 0
}

type ViewRanker struct {
	PredictedBoost float64
	CostAware      bool

	rel      map[string]int
	maxScore int
}

const DefaultPredictedBoost = 1.5

func (r ViewRanker) Prepare(_ Request, related []RelatedFunction) Ranker {
	p := ViewRanker{PredictedBoost: r.PredictedBoost, CostAware: r.CostAware, rel: map[string]int{}}
	if p.PredictedBoost == 0 {
		p.PredictedBoost = DefaultPredictedBoost
	}
	for _, rf := range related {
		p.rel[rf.SQLName] = rf.Score
		p.maxScore = max(p.maxScore, rf.Score)
	}
	return p
}

func (r ViewRanker) Score(it ContextItem) float64 {
	weighted, sum := 0.0, 0
	for _, u := range it.UsedBy {
		w := 1.0
		if r.maxScore > 0 {
			w += float64(r.rel[u]) / float64(r.maxScore)
		}
		weighted += w
		sum += r.rel[u]
	}
	s := weighted / float64(max(it.Dist, 1))
	if it.Predicted {
		boost := r.PredictedBoost
		if boost == 0 {
			boost = DefaultPredictedBoost
		}
		s += boost
	}
	s += 1e-6 * float64(sum)
	if r.CostAware && it.Tokens > 32 {
		s /= math.Sqrt(float64(it.Tokens) / 32)
	}
	return s
}

type DistanceRanker struct{}

func (DistanceRanker) Score(it ContextItem) float64 { return 1 / float64(max(it.Dist, 1)) }
