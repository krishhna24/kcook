package characterize

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/krishhna24/kcook/internal/engine"
	"github.com/krishhna24/kcook/internal/index"
)

type Input struct {
	Request       Request
	Index         *index.Index
	Registrations []engine.Registration
	Source        Source
	Options       Options
}

type Options struct {
	Related   RelatedOptions
	Context   ContextOptions
	Templates TemplateOptions
}

func Characterize(ctx context.Context, in Input) (*Report, error) {
	if in.Index == nil || in.Source == nil {
		return nil, errors.New("characterize: Index and Source are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ix, req := in.Index, in.Request

	related, err := FindRelated(req, in.Registrations, ix, in.Options.Related)
	if err != nil {
		return nil, fmt.Errorf("find related: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	bundle, err := BuildContext(ix, in.Source, req, related, in.Options.Context)
	if err != nil {
		return nil, fmt.Errorf("build context: %w", err)
	}
	bundle.TargetFiles = RankTargetFiles(related)
	if len(bundle.TargetFiles) > 0 {
		bundle.Guards = TargetGuards(ix, req, related, bundle.TargetFiles[0].Path)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	skels, err := Skeletons(ix, in.Source, related)
	if err != nil {
		return nil, fmt.Errorf("skeletons: %w", err)
	}
	rep := &Report{Request: req, Related: related, Context: bundle, Templates: MineTemplates(skels, in.Options.Templates)}
	if len(req.Mask) > 0 {
		masked := MaskedSymbols(ix, in.Registrations, req)
		truth, err := GroundTruth(ix, masked, func(e index.Edge) (index.Edge, Verdict) { return ScopeEdge(ix, e) })
		if err != nil {
			return nil, fmt.Errorf("ground truth: %w", err)
		}
		r := ContextRecall(bundle, truth)
		rep.Recall = &r
	}
	rep.AttachNames(ix)
	return rep, nil
}

func Skeletons(ix *index.Index, src Source, related []RelatedFunction) ([]Skeleton, error) {
	var out []Skeleton
	for _, r := range related {
		id, ok := r.primaryCallback()
		if !ok {
			continue
		}
		sym, ok := ix.Symbol(id)
		if !ok {
			continue
		}
		text, err := SymbolText(src, sym)
		if err != nil {
			return nil, err
		}
		lines, err := NormalizeBody(text, CalleeNames(ix, sym.ID))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sym.Name, err)
		}
		out = append(out, Skeleton{Callback: sym.Name, Lines: lines})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Callback < out[j].Callback })
	return out, nil
}

func CalleeNames(ix *index.Index, id index.SymbolID) map[string]bool {
	keep := map[string]bool{}
	for _, e := range ix.Edges {
		if e.From != id {
			continue
		}
		e2, v := ScopeEdge(ix, e)
		if v == Drop {
			continue
		}
		if s, ok := ix.Symbol(e2.To); ok {
			keep[s.Name] = true
		}
	}
	return keep
}

func (r *Report) AttachNames(ix *index.Index) {
	r.names = map[index.SymbolID]index.Symbol{}
	add := func(id index.SymbolID) {
		if s, ok := ix.Symbol(id); ok {
			r.names[id] = s
		}
	}
	for _, rf := range r.Related {
		for _, id := range rf.Callbacks {
			add(id)
		}
	}
	if r.Recall != nil {
		for _, id := range r.Recall.Missed {
			add(id)
		}
		for _, id := range r.Recall.Extra {
			add(id)
		}
	}
}
