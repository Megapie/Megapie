package gateway

import (
	"github.com/yetone/magpie/internal/provider"
)

// The bodies below are written from Vercel's own docs
// (vercel.com/docs/ai-gateway/token-pass, Errors, last updated
// 2026-12-17), not from a reply captured from Vercel: the docs give the
// type and the message's start, and the 429's reset time "in UTC" after
// it, without its format, so the times here are two guesses at it and one
// with none (justacati on X).
const (
	vercelWindowRefusal = `{"error":{"message":"Your Vercel Token Pass 5-hour limit is used up.","type":"rate_limit_exceeded"}}`
	vercelSpentRefusal  = `{"error":{"message":"Your Vercel Token Pass credits are used up until your next billing cycle.","type":"no_providers_available"}}`
	vercelModelRefusal  = `{"error":{"message":"This API key is scoped to Vercel Token Pass and can only be used with Token Pass models.","type":"no_providers_available"}}`
	vercelNoPassRefusal = `{"error":{"message":"This API key requires an active Vercel Token Pass.","type":"no_providers_available"}}`
)

func vercelKey() candidate {
	return candidate{p: provider.Provider{ID: "vercel", Name: "Vercel AI Gateway", Preset: "vercel", Key: "k", Chat: "https://ai-gateway.vercel.sh/v1"}, model: "anthropic/claude-sonnet-4.6", rest: "vercel"}
}

func wakeAll(c candidate) {
	clearRest(c.restKey())
	clearRest(c.restID())
}
