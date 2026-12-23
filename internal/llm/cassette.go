package llm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Mode string

const (
	ModeReplay      Mode = "replay"
	ModeRecord      Mode = "record"
	ModePassthrough Mode = "passthrough"
)

const (
	keyVersion       = "kcook-llm-cassette-v1"
	scopedKeyVersion = "kcook-llm-cassette-v2"
)

var ErrCassetteMiss = errors.New("llm: no recorded cassette for request")

func CanonicalRequest(req Request) ([]byte, error) {
	var err error
	c := req
	if c.JSONSchema, err = canonicalJSON(c.JSONSchema); err != nil {
		return nil, fmt.Errorf("json_schema: %w", err)
	}
	c.Tools = append([]Tool(nil), req.Tools...)
	for i := range c.Tools {
		if c.Tools[i].InputSchema, err = canonicalJSON(c.Tools[i].InputSchema); err != nil {
			return nil, fmt.Errorf("tool %q input_schema: %w", c.Tools[i].Name, err)
		}
	}
	c.Messages = append([]Message(nil), req.Messages...)
	for i := range c.Messages {
		calls := append([]ToolCall(nil), c.Messages[i].ToolCalls...)
		for j := range calls {
			if calls[j].Input, err = canonicalJSON(calls[j].Input); err != nil {
				return nil, fmt.Errorf("message %d tool call %q input: %w", i, calls[j].Name, err)
			}
		}
		c.Messages[i].ToolCalls = calls
		if c.Messages[i].ProviderContent, err = canonicalJSON(c.Messages[i].ProviderContent); err != nil {
			return nil, fmt.Errorf("message %d provider_content: %w", i, err)
		}
	}
	return json.Marshal(c)
}

func canonicalJSON(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing data after JSON value")
	}
	return json.Marshal(v)
}

func RequestKey(req Request) (string, error) {
	b, err := CanonicalRequest(req)
	if err != nil {
		return "", err
	}
	return hashKey(keyVersion, b), nil
}

func hashKey(version string, parts ...[]byte) string {
	h := sha256.New()
	h.Write([]byte(version))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type Scope struct {
	Provider string `json:"provider,omitempty"`
	Host     string `json:"host,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
}

func (s Scope) IsZero() bool { return s == Scope{} }

func CallKey(s Scope, req Request) (string, error) {
	if s.IsZero() {
		return RequestKey(req)
	}
	b, err := CanonicalRequest(req)
	if err != nil {
		return "", err
	}
	sb, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return hashKey(scopedKeyVersion, sb, b), nil
}

func keyVersionOf(s Scope) string {
	if s.IsZero() {
		return keyVersion
	}
	return scopedKeyVersion
}

type cassetteFile struct {
	Version  string   `json:"version"`
	Key      string   `json:"key"`
	Scope    *Scope   `json:"scope,omitempty"`
	Request  Request  `json:"request"`
	Response Response `json:"response"`
}

type CassetteOptions struct {
	Provider string
	BaseURL  string
	LegacyV1 bool
	Now      func() time.Time
}

type Cassette struct {
	dir      string
	mode     Mode
	inner    Client
	identity Scope
	legacyV1 bool
	now      func() time.Time
}

func NewCassette(dir string, mode Mode, inner Client, o CassetteOptions) (*Cassette, error) {
	switch mode {
	case ModeReplay:
	case ModeRecord, ModePassthrough:
		if inner == nil {
			return nil, fmt.Errorf("llm: mode %q needs an inner client", mode)
		}
	default:
		return nil, fmt.Errorf("llm: unknown cassette mode %q", mode)
	}
	if mode != ModePassthrough && dir == "" {
		return nil, fmt.Errorf("llm: mode %q needs a cassette directory", mode)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Cassette{
		dir: dir, mode: mode, inner: inner, identity: Scope{Provider: o.Provider, Host: HostOf(o.BaseURL)},
		legacyV1: o.LegacyV1, now: o.Now,
	}, nil
}

func (c *Cassette) ScopeFor(ctx context.Context) Scope {
	s := c.identity
	s.Attempt = AttemptFrom(ctx)
	return s
}

func (c *Cassette) Path(key string) string { return filepath.Join(c.dir, key+".json") }

func (c *Cassette) Complete(ctx context.Context, req Request) (Response, error) {
	scope := c.ScopeFor(ctx)
	key, err := CallKey(scope, req)
	if err != nil {
		return Response{}, fmt.Errorf("llm: cassette key: %w", errors.Join(err, ErrNotSent))
	}
	if c.mode == ModeReplay {
		resp, err := c.replay(key, keyVersionOf(scope))
		if errors.Is(err, ErrCassetteMiss) && c.legacyV1 && scope.Attempt == 0 && !scope.IsZero() {
			if v1, kerr := RequestKey(req); kerr == nil {
				if r, err1 := c.replay(v1, keyVersion); err1 == nil {
					resp, key, err = r, v1, nil
				}
			}
		}
		if err != nil {
			return resp, err
		}
		finishMeta(&resp, req, scope, key, c.now(), true)
		return resp, nil
	}

	resp, err := c.inner.Complete(ctx, req)
	if err != nil {
		return resp, err
	}
	finishMeta(&resp, req, scope, key, c.now(), false)
	if c.mode == ModePassthrough {
		resp.Meta.CassetteKey = ""
		return resp, nil
	}
	if err := c.write(key, scope, req, resp); err != nil {
		return resp, fmt.Errorf("llm: record cassette: %w", err)
	}
	return resp, nil
}

func (c *Cassette) replay(key, version string) (Response, error) {
	b, err := os.ReadFile(c.Path(key))
	if errors.Is(err, os.ErrNotExist) {
		return Response{}, fmt.Errorf("%w %s (record it with mode %q): %w",
			ErrCassetteMiss, c.Path(key), ModeRecord, ErrNotSent)
	}
	if err != nil {
		return Response{}, errors.Join(err, ErrNotSent)
	}
	var f cassetteFile
	if err := json.Unmarshal(b, &f); err != nil {
		return Response{}, fmt.Errorf("llm: corrupt cassette %s: %w", c.Path(key), errors.Join(err, ErrNotSent))
	}
	if f.Version != version || f.Key != key {
		return Response{}, fmt.Errorf("llm: cassette %s has version %q key %q, want %q %q: %w",
			c.Path(key), f.Version, f.Key, version, key, ErrNotSent)
	}
	return f.Response, nil
}

func (c *Cassette) write(key string, scope Scope, req Request, resp Response) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	f := cassetteFile{Version: keyVersionOf(scope), Key: key, Request: req, Response: resp}
	if !scope.IsZero() {
		f.Scope = &scope
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, key+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), c.Path(key))
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}
