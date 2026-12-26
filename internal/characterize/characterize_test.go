package characterize

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestCharacterizeGolden(t *testing.T) {
	for _, c := range []struct {
		task string
		opts Options
	}{
		{"yearweek", Options{}},
		{"instr", Options{Context: ContextOptions{Hops: 1, Budget: Budget{MaxTokens: 150}}}},
	} {
		t.Run(c.task, func(t *testing.T) {
			f := loadFixture(t)
			rep, err := Characterize(context.Background(), Input{
				Request: loadTaskReq(t, c.task), Index: f.ix, Registrations: f.regs, Source: f.src, Options: c.opts,
			})
			notImplemented(t, err, "the M2 stages (run the stage tests first)")
			var buf bytes.Buffer
			if err := WriteMarkdown(&buf, rep); err != nil {
				t.Fatal(err)
			}
			golden(t, c.task+".md", buf.Bytes())
		})
	}
}

func TestCharacterizeCancelled(t *testing.T) {
	f := loadFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Characterize(ctx, Input{Request: loadTaskReq(t, "yearweek"), Index: f.ix, Registrations: f.regs, Source: f.src})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestCharacterizeNeedsInput(t *testing.T) {
	if _, err := Characterize(context.Background(), Input{}); err == nil {
		t.Error("no index: want an error")
	}
}
