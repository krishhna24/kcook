package llm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
)

func Fallback(inner Client, models []string) Client {
	if len(models) == 0 {
		return inner
	}
	return ClientFunc(func(ctx context.Context, req Request) (Response, error) {
		requested := req.Model
		resp, err := inner.Complete(ctx, req)
		for _, m := range models {
			if !IsOverloaded(err) || ctx.Err() != nil {
				break
			}
			prev := err
			req.Model = m
			resp, err = inner.Complete(ctx, req)
			if errors.Is(err, ErrNotSent) {
				return Response{}, fmt.Errorf("%w (fallback to %s not sent: %s)", prev, m, err.Error())
			}
		}
		if req.Model == requested {
			return resp, err
		}
		if err != nil {
			return resp, fmt.Errorf("llm: %s overloaded, fallback to %s: %w", requested, req.Model, err)
		}
		meta := cloneMeta(resp.Meta)
		meta.RequestedModel, meta.FallbackModel, meta.ModelMismatch = requested, req.Model, true
		meta.ServedModel = cmp.Or(meta.ServedModel, resp.Model, req.Model)
		resp.Meta = meta
		return resp, nil
	})
}

func ModelUsed(req Request, resp Response) string {
	if resp.Meta != nil && resp.Meta.FallbackModel != "" {
		return resp.Meta.FallbackModel
	}
	return req.Model
}
