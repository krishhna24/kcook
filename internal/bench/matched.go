package bench

import (
	"context"
	"errors"
	"fmt"

	"github.com/krishhna24/kcook/internal/llm"
)

type DirectMatched struct {
	Direct       *LLMBaseline
	Peer         string
	Visible      Validator
	VisibleCases int
	Label        string
}

var _ Dependent = (*DirectMatched)(nil)

func MatchedSampleIndex(j, s int) int { return 1_000_000 + 1_000*j + s }

func (d *DirectMatched) Name() string {
	if d.Label != "" {
		return d.Label
	}
	return "direct-matched"
}

func (d *DirectMatched) DependsOn() string { return d.Peer }

func VisibleTask(t Task, n int) Task {
	if n <= 0 {
		n = 2
	}
	v := t
	v.Tests = append([]TestCase(nil), t.Tests[:min(n, len(t.Tests))]...)
	return v
}

func SampleBudget(peer Record) int {
	if peer.LLM == nil || peer.LLM.Calls < 1 {
		return 1
	}
	return peer.LLM.Calls
}

func (d *DirectMatched) Run(ctx context.Context, t Task) (Attempt, error) {
	if d.Direct == nil || d.Visible == nil || d.Peer == "" {
		return Attempt{}, errors.New("bench: direct-matched needs Direct, Visible and Peer")
	}
	peer, ok := PeerRecord(ctx, d.Peer, t.ID)
	if !ok {
		return Attempt{}, fmt.Errorf("bench: direct-matched: no final %s attempt on %s to match", d.Peer, t.ID)
	}
	n := SampleBudget(peer)
	j := llm.AttemptFrom(ctx)
	vt := VisibleTask(t, d.VisibleCases)
	var total Attempt
	total.SampleBudget = n
	best, bestScore := Attempt{}, -1
	for s := range n {
		if err := ctx.Err(); err != nil {
			break
		}
		a, err := d.Direct.Run(llm.WithAttempt(ctx, MatchedSampleIndex(j, s)), t)
		total.Samples++
		total.Tokens = addTokens(total.Tokens, a.Tokens)
		total.CostUSD += a.CostUSD
		total.WallTime += a.WallTime
		if err != nil {
			if s == 0 && bestScore < 0 {
				best, best.Err = a, err.Error()
			}
			continue
		}
		score := 0
		if a.Patch != "" {
			v, verr := d.Visible.Validate(ctx, vt, a)
			if verr != nil {
				return total, fmt.Errorf("bench: direct-matched: visible validation: %w", verr)
			}
			if v.Compiled {
				score++
			}
			for _, c := range v.Cases {
				if c.Pass {
					score++
				}
			}
			if v.Passed && len(vt.Tests) > 0 {
				score = len(vt.Tests) + 1
			}
		}
		if score > bestScore {
			best, bestScore = a, score
			best.Selected = s
			if score == len(vt.Tests)+1 && len(vt.Tests) > 0 {
				break
			}
		}
	}
	best.Tokens, best.CostUSD, best.WallTime = total.Tokens, total.CostUSD, total.WallTime
	best.Samples, best.SampleBudget = total.Samples, total.SampleBudget
	if err := ctx.Err(); err != nil && bestScore < 0 {
		return best, err
	}
	return best, nil
}

func addTokens(a, b Tokens) Tokens {
	return Tokens{Input: a.Input + b.Input, Output: a.Output + b.Output, CacheRead: a.CacheRead + b.CacheRead, CacheWrite: a.CacheWrite + b.CacheWrite}
}
