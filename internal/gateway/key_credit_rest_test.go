package gateway

import (
	"time"
)

// Out-of-money refusals as vendors send them. OpenAI's: its legacy body
// (type and code insufficient_quota, the message every client has seen),
// and its billing codes (developers.openai.com/api/docs/guides/error-codes:
// credit_balance_exhausted, organization_/project_spend_limit_exceeded,
// organization_usage_limit_exceeded, each a 429 whose type is still
// insufficient_quota; the page gives the cause, not the message, so the
// message here is the cause it gives). The others are the bodies magpie's
// tests already hold from their reporters.
const (
	openAIQuotaLegacy = `{"error":{"message":"You exceeded your current quota, please check your plan and billing details. For more information on this error, read the docs: https://platform.openai.com/docs/guides/error-codes/api-errors.","type":"insufficient_quota","param":null,"code":"insufficient_quota"}}`
	openAICreditsGone = `{"error":{"message":"Your organization has no prepaid credits remaining.","type":"insufficient_quota","param":null,"code":"credit_balance_exhausted"}}`
	openAISpendLimit  = `{"error":{"message":"Your project reached its enforced spend limit.","type":"insufficient_quota","param":null,"code":"project_spend_limit_exceeded"}}`
	deepSeekNoBalance = `{"error":{"message":"Insufficient Balance","type":"unknown_error","param":null,"code":"invalid_request_error"}}`
	anthropicTooLow   = `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`
	// OpenRouter: the request's size, not the balance spent
	openRouterAfford = `{"error":{"message":"This request requires more credits, or fewer max_tokens. You requested up to 65536 tokens, but can only afford 12000. To increase, visit https://openrouter.ai/settings/credits and add more credits","code":402,"metadata":{"provider_name":null}}}`
	// OpenRouter: its in-flight budget, a 402 sent with Retry-After
	openRouterInFlight = `{"error":{"code":402,"message":"Insufficient credits","metadata":{"limit_source":"openrouter_in_flight_budget"}}}`
)

// expire ends id's rest as if its time had passed, its note kept.
func expire(id string) {
	restingUntil.Lock()
	restingUntil.m[id] = time.Now().Add(-time.Second)
	restingUntil.Unlock()
}
