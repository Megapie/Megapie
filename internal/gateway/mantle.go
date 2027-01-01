package gateway

import (
	"github.com/yetone/magpie/internal/provider"
)

// Amazon Bedrock's Mantle endpoint (@marktoown on X) serves its OpenAI APIs
// under two prefixes, each model at one: most at /v1, OpenAI's closed GPT
// models and xAI's Grok at /openai/v1, as each model's card says. A model
// asked at the other is turned away with "model `x` isn't supported on
// this route". provider.MantleBase picks the prefix by the model's id;
// a model it guessed wrong (a maker the rule doesn't know yet) is asked
// again at the other one, and from then on there.

// mantleRoutes is whether a request of p's on to is placed by MantleBase:
// Mantle's chat completions and Responses. Its Messages are at /anthropic
// alone.
func mantleRoutes(p provider.Provider, to provider.Protocol) bool {
	return (to == provider.Chat || to == provider.Responses) && p.IsBedrockMantle()
}
