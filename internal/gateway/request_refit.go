package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/provider"
)

// Refit only the request to this account. Route owns any switch to another.
type requestRefit struct {
	s           *Server
	p           provider.Provider
	to          provider.Protocol
	model, path string
	body        []byte
	in          http.Header
}

func (q *requestRefit) apply(ctx context.Context, res *http.Response) (*http.Response, error) {
	var err error
	for _, refit := range [...]func(context.Context, *http.Response) (*http.Response, error){
		q.retryOnlySampling, q.refitOverCap, q.refitImageCap, q.refitOverOutput,
		q.mantleReroute, q.retryTokenField, q.retryThinking, q.retryAccount, q.retryAnthropic,
	} {
		if err != nil || res.StatusCode < 400 || q.p.PassesStatus(res.StatusCode) {
			break
		}
		res, err = refit(ctx, res)
	}
	return res, err
}

func (q *requestRefit) send(ctx context.Context, body []byte) (*http.Response, error) {
	return q.s.forwardOnce(ctx, q.p, q.to, q.path, upstreamBody{data: body}, q.in)
}

func (q *requestRefit) retryAccount(ctx context.Context, res *http.Response) (*http.Response, error) {
	if !q.p.Retries() {
		return res, nil
	}
	for range 3 {
		if res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusBadRequest {
			break
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		res.Body = io.NopCloser(bytes.NewReader(b))
		if !q.p.Retry(ctx, q.body, res.StatusCode, b) {
			break
		}
		// Auto can pick a model that requires a different API (#256).
		if m := q.p.AutoNext(ctx); m != "" && !slices.Contains(q.s.usable(q.p, m), q.to) {
			break
		}
		var err error
		if res, err = q.send(ctx, q.body); err != nil || q.p.PassesStatus(res.StatusCode) {
			return res, err
		}
	}
	return res, nil
}
