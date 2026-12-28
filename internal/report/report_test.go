package report

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
	"github.com/krishhna24/kcook/internal/store"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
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
		t.Fatalf("%v (run go test ./internal/report -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the golden file; run with -update and review the diff.\n--- got ---\n%s", name, got)
	}
}

var t0 = time.Date(2026, 12, 29, 9, 30, 0, 0, time.UTC)

const sampleDiff = `diff --git a/src/func.c b/src/func.c
index 1111111..2222222 100644
--- a/src/func.c
+++ b/src/func.c
@@ -120,6 +120,14 @@ static void lengthFunc(
   }
 }

+/* median(X): <a & b> are escaped in HTML */
+static void medianStep(sqlite3_context *ctx, int argc, sqlite3_value **argv){
+  (void)argc;
+}
-  FUNCTION(length, 1, 0, 0, lengthFunc ),
+  FUNCTION(length, 1, 0, 0, lengthFunc ),
+  WAGGREGATE(median, 1, 0, 0, medianStep, medianFinal, 0, 0, 0),
`

func sample() Input {
	end := t0.Add(4*time.Minute + 12*time.Second)
	log := &store.SessionLog{
		Session: store.Session{
			ID: "s-20261229-median", RepoID: "a1b2c3d4e5f60718", WorkspaceRoot: "/home/u/.kcook/worktrees/s-20261229-median",
			Branch: "kcook/s-20261229-median", BaseCommit: "0123456789abcdef0123456789abcdef01234567", Status: store.SessionFailed,
			CreatedAt: t0, EndedAt: &end,
		},
		Steps: []store.Step{
			{
				Seq: 1, Op: "llm", Model: "placeholder-model", CassetteKey: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
				Usage: llm.Usage{InputTokens: 12000, OutputTokens: 900}, USD: new(0.165), Duration: 8200 * time.Millisecond, CreatedAt: t0.Add(2 * time.Second),
			},
			{Seq: 2, Op: "apply_patch", Duration: 40 * time.Millisecond, CreatedAt: t0.Add(11 * time.Second)},
			{Seq: 3, Op: "validate", Duration: 61 * time.Second, CreatedAt: t0.Add(12 * time.Second)},
			{
				Seq: 4, Op: "llm", Model: "placeholder-model", CassetteKey: "60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752",
				Error: "llm: http 529 | overloaded", Duration: 30 * time.Second, CreatedAt: t0.Add(75 * time.Second),
			},
			{
				Seq: 5, Op: "llm", Model: "placeholder-model", CassetteKey: "fd61a03af4f77d870fc21e05e7e80678095c92d808cfb3b5c279ee04c74aca13",
				Usage: llm.Usage{InputTokens: 14000, OutputTokens: 1100, CacheReadTokens: 10000}, USD: new(0.295), Duration: 9 * time.Second, CreatedAt: t0.Add(110 * time.Second),
			},
			{Seq: 6, Op: "validate", Duration: 70 * time.Second, CreatedAt: t0.Add(121 * time.Second)},
		},
		Validations: []store.Validation{
			{Seq: 3, Stage: "syntax", Verdict: "pass", Detail: json.RawMessage(`{}`)},
			{Seq: 3, Stage: "compliance", Verdict: "pass", Detail: json.RawMessage(`{}`)},
			{Seq: 3, Stage: "build", Verdict: "fail", Kind: "undeclared_identifier", Detail: json.RawMessage(`{"file":"src/func.c","line":131,"message":"'medianFinal' undeclared"}`)},
			{Seq: 6, Stage: "syntax", Verdict: "pass", Detail: json.RawMessage(`{}`)},
			{Seq: 6, Stage: "compliance", Verdict: "pass", Detail: json.RawMessage(`{}`)},
			{Seq: 6, Stage: "build", Verdict: "pass", Detail: json.RawMessage(`{}`)},
			{Seq: 6, Stage: "sql", Verdict: "fail", Kind: "wrong_result", Detail: json.RawMessage(`{"sql":"SELECT median(x) FROM t","expect":["2.5"],"got":["2"]}`)},
			{Seq: 6, Stage: "testfixture", Verdict: "skip"},
		},
	}
	return Input{Log: log, Diff: sampleDiff, PriceTableDate: "PLACEHOLDER prices (not real)"}
}

func TestMarkdownGolden(t *testing.T) {
	md, err := Markdown(sample())
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "session.md.golden", md)
}

func TestHTMLGolden(t *testing.T) {
	h, err := HTML(sample())
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "session.html.golden", h)
}

func TestHTMLSelfContained(t *testing.T) {
	h, _ := HTML(sample())
	low := strings.ToLower(h)
	for _, bad := range []string{"<script", "<link", "<img", "<iframe", "src=", "href=", "@import", "url(", "http://", "https://"} {
		if strings.Contains(low, bad) {
			t.Errorf("HTML contains %q: not self-contained", bad)
		}
	}
	for _, want := range []string{"prefers-color-scheme: dark", `name="color-scheme" content="light dark"`} {
		if !strings.Contains(h, want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if !strings.Contains(h, "&lt;a &amp; b&gt;") {
		t.Error("diff text is not HTML-escaped")
	}
}

func TestHTMLEscapesHostileText(t *testing.T) {
	in := sample()
	in.Log.Steps[3].Error = `<script>alert(1)</script>`
	in.Diff = "+<img src=x onerror=alert(1)>\n"
	h, err := HTML(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h, "<script>") || strings.Contains(h, "<img") {
		t.Error("untrusted text reached the HTML unescaped")
	}
}

func TestSummary(t *testing.T) {
	s := Summarize(sample().Log)
	if s.Steps != 6 || s.FailedSteps != 1 || s.Unpriced != 1 || s.FinalVerdict != "fail" {
		t.Errorf("summary = %+v", s)
	}
	if s.USD < 0.4599 || s.USD > 0.4601 || s.Usage.InputTokens != 26000 || s.Elapsed != 252*time.Second {
		t.Errorf("summary = %+v", s)
	}
	tl := Timeline(sample().Log)
	if len(tl) != 2 || tl[0].Verdict != "fail" || tl[0].Offset != 12*time.Second || len(tl[1].Stages) != 5 {
		t.Errorf("timeline = %+v", tl)
	}
	if v := groupVerdict([]store.Validation{{Stage: "build", Verdict: "pass"}, {Stage: "sql", Verdict: "skip"}}); v != "incomplete" {
		t.Errorf("required skip: verdict = %s", v)
	}
	l3 := []store.Validation{
		{Stage: "build", Verdict: "pass"},
		{Stage: "sql", Verdict: "pass"},
		{Stage: "boundary", Verdict: "skip"},
		{Stage: "consistency", Verdict: "skip"},
		{Stage: "testfixture", Verdict: "skip"},
	}
	if v := groupVerdict(l3); v != "pass" {
		t.Errorf("optional skips: verdict = %s", v)
	}
}

func TestMarkdownEdges(t *testing.T) {
	if _, err := Markdown(Input{}); err == nil {
		t.Error("nil log: want error")
	}
	if _, err := HTML(Input{}); err == nil {
		t.Error("nil log: want error")
	}
	empty := Input{Log: &store.SessionLog{Session: store.Session{ID: "e", Status: store.SessionRunning, CreatedAt: t0}}}
	md, _ := Markdown(empty)
	for _, want := range []string{"No steps recorded.", "Never validated.", "No changes.", "| Final verdict | none |", "| Price table date | not recorded |"} {
		if !strings.Contains(md, want) {
			t.Errorf("empty report lacks %q:\n%s", want, md)
		}
	}
	in := sample()
	in.Diff = "+```\n+x\n"
	md, _ = Markdown(in)
	if !strings.Contains(md, "````diff\n+```\n+x\n````\n") {
		t.Errorf("fence not lengthened:\n%s", md)
	}
}

func TestFromStore(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := st.CreateSession(ctx, store.Session{ID: "s1", RepoID: "r", Branch: "kcook/s1", CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	c := llm.Observe(llm.NewFake(llm.Reply("x", llm.Usage{InputTokens: 10, OutputTokens: 2})),
		st.StepRecorder(ctx, "s1", store.StepRecorderOptions{Prices: llm.PlaceholderPrices()}))
	if _, err := c.Complete(ctx, llm.Request{Model: llm.PlaceholderModel, MaxTokens: 5}); err != nil {
		t.Fatal(err)
	}
	seq, err := st.AppendStep(ctx, store.Step{SessionID: "s1", Op: "validate", CreatedAt: t0.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddValidation(ctx, store.Validation{SessionID: "s1", Seq: seq, Stage: "build", Verdict: "pass"}); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, "s1", store.SessionSucceeded, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	log, err := st.LoadSession(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Write(dir, Input{Log: log, Diff: "+x\n"}); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	h, _ := os.ReadFile(filepath.Join(dir, "report.html"))
	if !strings.Contains(string(md), "| Final verdict | pass |") || !strings.Contains(string(md), "$0.0002") || !strings.Contains(string(h), "succeeded") {
		t.Errorf("report:\n%s", md)
	}
}
