package llm

import (
	"context"
	"time"
)

type Call struct {
	Key        string
	Request    Request
	Response   Response
	Err        error
	Started    time.Time
	Duration   time.Duration
	Attempt    int
	Meta       *CallMeta
	ErrorClass ErrorClass
	Retries    int
}

func Observe(inner Client, fn func(Call)) Client {
	return ClientFunc(func(ctx context.Context, req Request) (Response, error) {
		start := time.Now()
		resp, err := inner.Complete(ctx, req)
		c := Call{
			Request: req, Response: resp, Err: err, Started: start, Duration: time.Since(start),
			Attempt: AttemptFrom(ctx), Meta: resp.Meta, ErrorClass: ClassOf(err), Retries: RetriesOf(err),
		}
		if resp.Meta != nil && resp.Meta.CassetteKey != "" {
			c.Key = resp.Meta.CassetteKey
		} else {
			c.Key, _ = CallKey(Scope{Attempt: c.Attempt}, req)
		}
		if err == nil && resp.Meta != nil {
			c.Retries = resp.Meta.Retries
		}
		fn(c)
		return resp, err
	})
}
