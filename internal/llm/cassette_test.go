package llm

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden cassettes in testdata")

func goldenRequest() Request {
	return Request{
		Model:       PlaceholderModel,
		System:      "You are a careful C programmer.",
		Messages:    []Message{{Role: RoleUser, Content: "Name the SQLite callback for instr()."}},
		MaxTokens:   64,
		Temperature: new(0.0),
		JSONSchema:  json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`),
	}
}

const goldenKey = "cd79229c37124be99abb3a44926d50261262b9d7b3f0dfc77db0d17e8cdf507b"

func TestGoldenCassette(t *testing.T) {
	req := goldenRequest()
	key, err := RequestKey(req)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("testdata", "cassettes")
	if *update {
		fake := NewFake(FakeStep{Response: Response{
			Model: PlaceholderModel, Content: `{"name":"instrFunc"}`, StopReason: StopEndTurn,
			Usage: Usage{InputTokens: 40, OutputTokens: 8},
		}})
		rec, err := NewCassette(dir, ModeRecord, fake, CassetteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rec.Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %s", key)
	}
	if key != goldenKey {
		t.Fatalf("RequestKey(goldenRequest) = %s, want %s\n(the canonical form changed; re-record cassettes and update goldenKey)", key, goldenKey)
	}

	rep, err := NewCassette(dir, ModeReplay, nil, CassetteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := rep.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != `{"name":"instrFunc"}` || resp.Usage.InputTokens != 40 || resp.StopReason != StopEndTurn {
		t.Fatalf("replayed %+v", resp)
	}
}

func TestRequestKeyCanonicalizesRawJSON(t *testing.T) {
	a := goldenRequest()
	a.Tools = []Tool{{Name: "grep", InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)}}
	a.Messages = append(a.Messages, Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "1", Name: "grep", Input: json.RawMessage(`{"q":"instr","n":1.50}`)}}})

	b := goldenRequest()
	b.JSONSchema = json.RawMessage(" {\"required\":[\"name\"],\n \"properties\":{\"name\":{\"type\":\"string\"}}, \"type\":\"object\"} ")
	b.Tools = []Tool{{Name: "grep", InputSchema: json.RawMessage(`{ "properties": {"q": {"type":"string"}}, "type": "object" }`)}}
	b.Messages = append(b.Messages, Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "1", Name: "grep", Input: json.RawMessage(`{"n":1.50, "q":"instr"}`)}}})

	ka, err := RequestKey(a)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := RequestKey(b)
	if err != nil {
		t.Fatal(err)
	}
	if ka != kb {
		t.Fatalf("equivalent requests got different keys:\n%s\n%s", ka, kb)
	}
	if string(b.Tools[0].InputSchema) == string(a.Tools[0].InputSchema) {
		t.Fatal("CanonicalRequest mutated its input")
	}
}

func TestRequestKeyDistinguishes(t *testing.T) {
	base, _ := RequestKey(goldenRequest())
	cases := map[string]func(*Request){
		"temperature unset vs 0": func(r *Request) { r.Temperature = nil },
		"content":                func(r *Request) { r.Messages[0].Content += "?" },
		"model":                  func(r *Request) { r.Model = "other" },
		"max tokens":             func(r *Request) { r.MaxTokens++ },
		"schema value":           func(r *Request) { r.JSONSchema = json.RawMessage(`{"type":"array"}`) },
		"number precision":       func(r *Request) { r.JSONSchema = json.RawMessage(`{"maximum":1.0000000000000001}`) },
	}
	seen := map[string]string{base: "base"}
	for name, mutate := range cases {
		r := goldenRequest()
		mutate(&r)
		k, err := RequestKey(r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if prev, dup := seen[k]; dup {
			t.Errorf("%s: same key as %s", name, prev)
		}
		seen[k] = name
	}
}

func TestRequestKeyRejectsInvalidJSON(t *testing.T) {
	r := goldenRequest()
	r.JSONSchema = json.RawMessage(`{"type":`)
	if _, err := RequestKey(r); err == nil {
		t.Fatal("want error for malformed schema")
	}
	r.JSONSchema = json.RawMessage(`{} {}`)
	if _, err := RequestKey(r); err == nil {
		t.Fatal("want error for trailing data")
	}
}

func TestRecordThenReplay(t *testing.T) {
	dir := t.TempDir()
	fake := NewFake(Reply("hello", Usage{InputTokens: 3, OutputTokens: 1}))
	rec, err := NewCassette(dir, ModeRecord, fake, CassetteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	req := goldenRequest()
	if _, err := rec.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	key, _ := RequestKey(req)
	if _, err := os.Stat(rec.Path(key)); err != nil {
		t.Fatalf("cassette not written: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}

	rep, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{})
	for i := range 2 {
		resp, err := rep.Complete(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Content != "hello" || resp.Usage.OutputTokens != 1 {
			t.Fatalf("replay %d: %+v", i, resp)
		}
	}
	if len(fake.Requests()) != 1 {
		t.Fatalf("inner client called %d times, want 1", len(fake.Requests()))
	}
}

func TestReplayMiss(t *testing.T) {
	rep, _ := NewCassette(t.TempDir(), ModeReplay, nil, CassetteOptions{})
	_, err := rep.Complete(context.Background(), goldenRequest())
	if !errors.Is(err, ErrCassetteMiss) || !errors.Is(err, ErrNotSent) {
		t.Fatalf("err = %v, want ErrCassetteMiss and ErrNotSent", err)
	}
}

func TestReplayRejectsCorruptOrMismatchedCassette(t *testing.T) {
	dir := t.TempDir()
	rep, _ := NewCassette(dir, ModeReplay, nil, CassetteOptions{})
	req := goldenRequest()
	key, _ := RequestKey(req)

	if err := os.WriteFile(rep.Path(key), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rep.Complete(context.Background(), req); err == nil || errors.Is(err, ErrCassetteMiss) {
		t.Fatalf("corrupt: err = %v", err)
	}

	b, _ := json.Marshal(cassetteFile{Version: keyVersion, Key: "something-else"})
	if err := os.WriteFile(rep.Path(key), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rep.Complete(context.Background(), req); err == nil {
		t.Fatal("mismatched key: want error")
	}
}

func TestRecordSkipsFailedCalls(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("provider down")
	rec, _ := NewCassette(dir, ModeRecord, NewFake(FakeStep{Err: boom}), CassetteOptions{})
	if _, err := rec.Complete(context.Background(), goldenRequest()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("failed call was recorded: %v", files)
	}
}

func TestPassthroughWritesNothing(t *testing.T) {
	dir := t.TempDir()
	pass, _ := NewCassette(dir, ModePassthrough, NewFake(Reply("x", Usage{})), CassetteOptions{})
	if resp, err := pass.Complete(context.Background(), goldenRequest()); err != nil || resp.Content != "x" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("passthrough wrote %v", files)
	}
}

func TestNewCassetteValidates(t *testing.T) {
	if _, err := NewCassette("d", ModeRecord, nil, CassetteOptions{}); err == nil {
		t.Error("record without inner: want error")
	}
	if _, err := NewCassette("", ModeReplay, nil, CassetteOptions{}); err == nil {
		t.Error("replay without dir: want error")
	}
	if _, err := NewCassette("d", "bogus", nil, CassetteOptions{}); err == nil {
		t.Error("unknown mode: want error")
	}
}
