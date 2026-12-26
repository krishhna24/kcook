package characterize

import (
	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

type Reason string

const (
	ReasonSameMacro    Reason = "same_macro"
	ReasonSameTable    Reason = "same_table"
	ReasonSameCategory Reason = "same_category"
	ReasonSameNArg     Reason = "same_narg"
)

var reasonWeight = map[Reason]int{
	ReasonSameMacro:    3,
	ReasonSameTable:    2,
	ReasonSameCategory: 0,
	ReasonSameNArg:     1,
}

var reasonOrder = []Reason{ReasonSameMacro, ReasonSameTable, ReasonSameCategory, ReasonSameNArg}

type RelatedFunction struct {
	SQLName      string                    `json:"sql_name"`
	Aliases      []string                  `json:"aliases"`
	NArgs        []int                     `json:"nargs"`
	Registration engine.Registration       `json:"registration"`
	Category     Category                  `json:"category"`
	Reasons      []Reason                  `json:"reasons"`
	Score        int                       `json:"score"`
	Callbacks    map[string]index.SymbolID `json:"callbacks"`
	Missing      []string                  `json:"missing,omitempty"`
}

type RelatedOptions struct {
	MaxRelated int
	Diverse    bool
}

const DefaultMaxRelated = 8

type ContextItem struct {
	Symbol    index.Symbol `json:"symbol"`
	Dist      int          `json:"dist"`
	UsedBy    []string     `json:"used_by"`
	Decl      string       `json:"decl"`
	Body      string       `json:"body,omitempty"`
	Tokens    int          `json:"tokens"`
	Score     float64      `json:"score"`
	Predicted bool         `json:"predicted,omitempty"`
}

func (rf RelatedFunction) primaryCallback() (index.SymbolID, bool) {
	if id, ok := rf.Callbacks["xFunc"]; ok {
		return id, true
	}
	id, ok := rf.Callbacks["xStep"]
	return id, ok
}

func (it ContextItem) RefCount() int { return len(it.UsedBy) }

type Verdict string

const (
	Keep    Verdict = "keep"
	Rebound Verdict = "rebound"
	Drop    Verdict = "drop"
)

type ScopeNote struct {
	FromName string  `json:"from_name"`
	FromFile string  `json:"from_file"`
	ToName   string  `json:"to_name"`
	ToFile   string  `json:"to_file"`
	NewFile  string  `json:"new_file,omitempty"`
	Verdict  Verdict `json:"verdict"`
}

type TargetFile struct {
	Path   string   `json:"path"`
	Tables []string `json:"tables"`
	Score  int      `json:"score"`
}

type Guards struct {
	Registration []string `json:"registration"`
	Callback     []string `json:"callback"`
}

type ContextBundle struct {
	Items       []ContextItem `json:"items"`
	Cut         []ContextItem `json:"cut"`
	Scoped      []ScopeNote   `json:"scoped"`
	TargetFiles []TargetFile  `json:"target_files"`
	Guards      Guards        `json:"guards"`
	Tokens      int           `json:"tokens"`
	Budget      Budget        `json:"budget"`
}

func (b ContextBundle) IDs() []index.SymbolID {
	out := make([]index.SymbolID, len(b.Items))
	for i, it := range b.Items {
		out[i] = it.Symbol.ID
	}
	return out
}

type ContextOptions struct {
	Hops     int
	MaxFanIn int
	Bodies   []string
	Budget   Budget
	Ranker   Ranker
	Predict  bool
}

const DefaultHops = 2

type Budget struct {
	MaxTokens int `json:"max_tokens"`
}

type Ranker interface {
	Score(it ContextItem) float64
}

type Preparer interface {
	Ranker
	Prepare(req Request, related []RelatedFunction) Ranker
}

const Hole = "<HOLE>"

type Skeleton struct {
	Callback string   `json:"callback"`
	Lines    []string `json:"lines"`
}

type Template struct {
	Lines        []string `json:"lines"`
	Support      []string `json:"support"`
	ContentLines int      `json:"content_lines"`
}

type TemplateOptions struct {
	TopK            int
	MinContentLines int
}

const (
	DefaultTopK            = 3
	DefaultMinContentLines = 2
)

type Recall struct {
	Truth     int              `json:"truth"`
	Context   int              `json:"context"`
	Hits      int              `json:"hits"`
	Recall    float64          `json:"recall"`
	Precision float64          `json:"precision"`
	F1        float64          `json:"f1"`
	Missed    []index.SymbolID `json:"missed"`
	Extra     []index.SymbolID `json:"extra"`
}

type Report struct {
	Request   Request           `json:"request"`
	Related   []RelatedFunction `json:"related"`
	Context   ContextBundle     `json:"context"`
	Templates []Template        `json:"templates"`
	Recall    *Recall           `json:"recall,omitempty"`

	names map[index.SymbolID]index.Symbol
}
