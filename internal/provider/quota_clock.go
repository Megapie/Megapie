package provider

import (
	"context"
	"sync/atomic"
	"time"
)

type keptOnlyKey struct{}

// KeptOnly reuses a recent reading instead of polling a vendor again.
func KeptOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, keptOnlyKey{}, true)
}

func keptOnly(ctx context.Context) bool {
	b, _ := ctx.Value(keptOnlyKey{}).(bool)
	return b
}

// servedKept is whether a cache with a reading serves it as it is to a
// read made with ctx: allowances read only when asked and ctx not one
// asked for (#1518), or ctx kept only.
func servedKept(ctx context.Context) bool { return heldRead(ctx) || keptOnly(ctx) }

type readEveryKey struct{}

// ReadEvery is ctx for a read on a timer of every: Quotas serves what is
// kept when the vendors were read less than every ago.
func ReadEvery(ctx context.Context, every time.Duration) context.Context {
	return context.WithValue(ctx, readEveryKey{}, every)
}

// quotasReadAt is when Quotas last went to the vendors' caches for real
// (UnixNano; 0 for never): what it answered then was at most the caches'
// minute old, and a stale one was being read again.
var quotasReadAt atomic.Int64

// timedRead is ctx as Quotas reads with it: kept only when its timer's
// interval (ReadEvery) is covered by the last read, and that read's time
// set when this one goes out. One atomic load and store a call.
func timedRead(ctx context.Context, now time.Time) context.Context {
	if keptOnly(ctx) || heldRead(ctx) {
		return ctx
	}
	if every, _ := ctx.Value(readEveryKey{}).(time.Duration); every > 0 {
		if at := quotasReadAt.Load(); at != 0 && now.Sub(time.Unix(0, at)) < every {
			return KeptOnly(ctx)
		}
	}
	quotasReadAt.Store(now.UnixNano())
	return ctx
}
