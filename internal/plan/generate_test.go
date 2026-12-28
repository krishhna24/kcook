package plan

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/krishhna24/kcook/internal/llm"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

type byStrategy struct {
	plans map[StrategyID]llm.Response

	mu        sync.Mutex
	reqs      []llm.Request
	firstDone atomic.Bool
	early     atomic.Bool
	calls     atomic.Int32
}

func (f *byStrategy) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	n := f.calls.Add(1)
	if n > 1 && !f.firstDone.Load() {
		f.early.Store(true)
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	defer f.firstDone.Store(true)
	for id, resp := range f.plans {
		if strings.Contains(req.Messages[0].Content, `strategy "`+string(id)+`"`) {
			return resp, nil
		}
	}
	return llm.Response{}, errors.New("fake: unexpected strategy")
}

func ok(p Plan) llm.Response {
	return llm.Response{Content: wire(p), StopReason: llm.StopEndTurn, Model: DefaultModel, Usage: llm.Usage{InputTokens: 900, OutputTokens: 300, CacheReadTokens: 2000}}
}

func TestGenerateDistinctStrategies(t *testing.T) {
	good, helper, bad := goodPlan(), helperPlan(), badPlan()
	f := &byStrategy{plans: map[StrategyID]llm.Response{ReuseSibling: ok(good), NewHelperScratch: ok(helper), ReuseScratch: ok(bad)}}
	var calls []Call
	var mu sync.Mutex
	plans, err := Generate(context.Background(), f, testRequest(), testBundle(), Options{
		Related: testRelated(),
		OnCall:  func(c Call) { mu.Lock(); calls = append(calls, c); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 3 || plans[0].Strategy != ReuseSibling || plans[1].Strategy != NewHelperScratch || plans[2].Strategy != ReuseScratch {
		t.Fatalf("plans = %+v", plans)
	}
	if f.early.Load() {
		t.Fatal("a call started before the first (cache-writing) call returned")
	}
	if len(calls) != 3 {
		t.Fatalf("OnCall saw %d calls", len(calls))
	}

	pr, err := loadPrompts(PromptVersion)
	if err != nil {
		t.Fatal(err)
	}
	hash := pr.hash
	sys := f.reqs[0].System
	users := map[string]bool{}
	for _, r := range f.reqs {
		if r.System != sys {
			t.Error("system prompt differs between strategies: the cache prefix is not shared")
		}
		if !r.CacheSystem || r.Model != DefaultModel || r.MaxTokens != DefaultMaxTokens || r.Effort != DefaultEffort || string(r.JSONSchema) != string(Schema) || r.Temperature != nil {
			t.Errorf("request = %+v", r)
		}
		users[r.Messages[0].Content] = true
	}
	if len(users) != 3 {
		t.Fatal("user messages are not distinct per strategy")
	}
	for _, p := range plans {
		m := p.Meta
		if m == nil || m.PromptVersion != PromptVersion || m.TemplateHash != hash || len(m.PromptHash) != 64 || m.CassetteKey == "" || m.Usage.CacheReadTokens != 2000 || m.StopReason != llm.StopEndTurn {
			t.Fatalf("meta = %+v", m)
		}
	}
	if plans[0].Meta.PromptHash == plans[1].Meta.PromptHash {
		t.Fatal("prompt hash ignores the strategy")
	}
	for _, want := range []string{
		"yearweek(time_value text, modifier text, ...) -> text", "src/date.c (FuncDef tables: aDateTimeFuncs)",
		"static void computeYMD(DateTime *p);", "!SQLITE_OMIT_DATETIME_FUNCS", "PURE_DATE(date, -1, 0, 0, dateFunc) in aDateTimeFuncs", "→ NULL",
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestGeneratePartialFailure(t *testing.T) {
	wrong := goodPlan()
	f := &byStrategy{plans: map[StrategyID]llm.Response{
		ReuseSibling:     ok(goodPlan()),
		NewHelperScratch: {StopReason: llm.StopRefusal, StopDetail: "cyber"},
		ReuseScratch:     {Content: `{"strategy":`, StopReason: llm.StopEndTurn},
		NewHelperSibling: ok(wrong),
	}}
	f.plans[NewHelperSibling] = ok(wrong)
	plans, err := Generate(context.Background(), f, testRequest(), testBundle(), Options{N: 4, Sequential: true})
	if len(plans) != 1 || plans[0].Strategy != ReuseSibling {
		t.Fatalf("plans = %+v", plans)
	}
	if !errors.Is(err, ErrUnusableReply) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := errors.AsType[*StrategyError](err); !ok {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"newhelper-scratch", "refused", "cyber", "reuse-scratch", "newhelper-sibling", `got "reuse-sibling"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}

	boom := errors.New("boom")
	_, err = Generate(context.Background(), llm.NewFake(llm.FakeStep{Err: boom}), testRequest(), testBundle(), Options{N: 1})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := Generate(context.Background(), f, testRequest(), testBundle(), Options{N: 9}); err == nil {
		t.Fatal("N = 9 accepted")
	}
	_, err = Generate(context.Background(), llm.NewFake(llm.FakeStep{Response: llm.Response{StopReason: llm.StopMaxTokens}}), testRequest(), testBundle(), Options{N: 1})
	if !errors.Is(err, ErrUnusableReply) || !strings.Contains(err.Error(), "max_tokens") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateBudgetAndCassettes(t *testing.T) {
	dir := t.TempDir()
	f := &byStrategy{plans: map[StrategyID]llm.Response{ReuseSibling: ok(goodPlan()), NewHelperScratch: ok(helperPlan())}}
	rec, err := llm.New(llm.Options{Provider: f, Mode: llm.ModeRecord, CassetteDir: dir, CapUSD: 5, Prices: llm.AnthropicPrices()})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{N: 2, Related: testRelated()}
	p1, err := Generate(context.Background(), rec, testRequest(), testBundle(), opts)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 2 {
		t.Fatalf("recorded %d cassettes", len(files))
	}
	rep, err := llm.New(llm.Options{Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 5, Prices: llm.AnthropicPrices()})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := Generate(context.Background(), rep, testRequest(), testBundle(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p1, p2) {
		t.Fatal("replayed plans differ from recorded ones")
	}
	if rec.Spent() == 0 || rep.Spent() != rec.Spent() {
		t.Fatalf("spent %v (record) vs %v (replay)", rec.Spent(), rep.Spent())
	}
	req := testRequest()
	req.Description += " Changed."
	if _, err := Generate(context.Background(), rep, req, testBundle(), opts); !errors.Is(err, llm.ErrCassetteMiss) {
		t.Fatalf("err = %v", err)
	}

	tiny, _ := llm.New(llm.Options{Mode: llm.ModeReplay, CassetteDir: dir, CapUSD: 0.01, Prices: llm.AnthropicPrices()})
	if _, err := Generate(context.Background(), tiny, testRequest(), testBundle(), opts); !errors.Is(err, llm.ErrBudgetExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestPromptGolden(t *testing.T) {
	pr, err := loadPrompts(PromptVersion)
	if err != nil {
		t.Fatal(err)
	}
	d := newPromptData(testRequest(), testBundle(), Options{Related: testRelated()})
	d.Strategy = AllStrategies[0]
	sys, user, err := pr.render(d)
	if err != nil {
		t.Fatal(err)
	}
	got := "=== system ===\n" + sys + "\n=== user ===\n" + user + "\n"
	path := filepath.Join("testdata", "prompt_yearweek.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Fatalf("rendered prompt differs from %s; rerun with -update if intended\n%s", path, got)
	}
	seen := map[string]bool{}
	for _, s := range AllStrategies {
		d.Strategy = s
		_, u, err := pr.render(d)
		if err != nil {
			t.Fatal(err)
		}
		seen[u] = true
	}
	if len(seen) != len(AllStrategies) {
		t.Fatal("two strategies render the same user prompt")
	}
	if _, err := loadPrompts("v0"); err == nil {
		t.Fatal("missing prompt version accepted")
	}
}
