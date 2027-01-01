package gateway

import (
	"context"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// openAIReasoningSampling is body without temperature and top_p when it
// goes to a reasoning model of OpenAI's, on a server OpenAI's rules run,
// at a reasoning effort other than none. OpenAI's reasoning models (o1 and
// later, GPT-5 and later) take sampling only with reasoning off, at effort
// none, and answer anything else with a 400 that fails the whole request:
// "Unsupported value: 'temperature' does not support 0.1 with this model.
// Only the default (1) value is supported." (#7867, an OpenAI key in a
// routing group, gpt-6-luna and gpt-6.1-terra at reasoning_effort medium),
// or on Copilot "Unsupported parameter: 'temperature' is not supported
// with this model." (#6388, gpt-6-luna from a Messages client).
//
// Fitted on the body as it goes out (forwardOnce), after the user's own
// fields, so every route to it is alike: relayed on Chat or Responses,
// translated from another API, and a routing group's member, whose
// request the group builds before it knows which member serves it.
//
// The servers are OpenAI's own API with a key, Azure OpenAI and a Copilot
// account; the ChatGPT backend's account drops sampling already
// (codex_request.go). A relay, OpenRouter or a plugin keeps what the
// client sent: their rules are theirs, and a refusal there is read as it
// comes (refusedSampling). Effort none keeps it, as OpenAI takes it then.
// No effort at all keeps it for a model that has a none level, whose
// default OpenAI doesn't say (GPT-5.1's is none), and the refusal, if
// one comes, is asked again without and remembered for turns at the
// model's default (samplingClass); a model with no none level always
// reasons, and goes without.
//
// own: magpie's own request set the sampling itself (OwnSampling), and nobody else asked for it.
// It goes without on any server, a relay's and a plugin's too, unless
// its effort is none on a model known to take none: a relay passes it to
// OpenAI, whose 400 a first try was spent on, and at its default a model
// may reason (zyh6036 on X: 路由分类器 on GPT-6.2 Sol, refused).
func openAIReasoningSampling(p provider.Provider, to provider.Protocol, model string, body []byte, own bool) []byte {
	if to != provider.Chat && to != provider.Responses {
		return body
	}
	if !topGet(body, "temperature").Exists() && !topGet(body, "top_p").Exists() {
		return body
	}
	if !own && !openAIRules(p, to) {
		return body
	}
	if !openAIReasoningModel(model) {
		return body
	}
	takesNone := slices.Contains(p.Known(model), "none")
	switch e := bodyEffort(to, body); {
	case strings.EqualFold(e, "none") && (takesNone || !own):
		return body
	case e == "" && takesNone && !own:
		return body
	}
	return withoutFields(body, "temperature", "top_p")
}

// ownSamplingKey marks a request whose sampling magpie set (OwnSampling).
type ownSamplingKey struct{}

// OwnSampling is ctx for a request magpie makes of its own with
// temperature or top_p it chose, nobody else: a side call's cooler try
// such as Claude's sign-in check. Such sampling is left out for an OpenAI
// reasoning model wherever it goes (openAIReasoningSampling's own).
func OwnSampling(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownSamplingKey{}, true)
}

// ownSampling tells whether ctx's request carries sampling magpie set
// (OwnSampling).
func ownSampling(ctx context.Context) bool {
	own, _ := ctx.Value(ownSamplingKey{}).(bool)
	return own
}

// openAIRules is whether p's server is one whose sampling rules are
// OpenAI's: its API with a key (not a relay), Azure OpenAI, or a Copilot
// account, which serves OpenAI's models under their own names.
func openAIRules(p provider.Provider, to provider.Protocol) bool {
	if copilotAccount(p) {
		return true
	}
	if p.Account != nil {
		return false // a plugin, or another subscription
	}
	return p.IsAzure() || provider.OpenAIHost(provider.HostOf(p.Base(to)))
}

// openAIReasoningName is an OpenAI reasoning model's id: o1, o3, o4-mini
// and the like, and gpt-5 and later (gpt-5-mini, gpt-5.1, gpt-6-luna,
// gpt-6.1-terra, gpt-10…).
var openAIReasoningName = lazyre.New(`^(?:o[1-9]\d*(?:-|$)|gpt-(?:[5-9]|[1-9]\d+)(?:[.-]|$))`)

// openAIReasoningModel is whether model is one of OpenAI's reasoning
// models by its id. A chat variant (gpt-5-chat-latest) doesn't reason and
// keeps its sampling.
func openAIReasoningModel(model string) bool {
	m := strings.ToLower(model)
	return openAIReasoningName.MatchString(m) && !strings.Contains(m, "-chat")
}

// withoutFixedSampling is a Messages body without temperature and top_p
// when the provider's own list says its model takes neither
// (RejectsTemperature), as a Chat or Responses one goes: MiniMax fixes
// both on its Anthropic endpoint, where its presets are asked. A Claude is
// left to samplingAsTaken, which knows which of them refuse sampling.
func withoutFixedSampling(p provider.Provider, model string, body []byte) []byte {
	if anthropicModel.MatchString(model) || !p.RejectsTemperature(model) {
		return body
	}
	return withoutFields(body, "temperature", "top_p")
}
