package gateway

import (
	"net/http"
	"testing"
)

// openRouterHarness403 is OpenRouter's refusal of a free model to a
// request not from an agent app it lists, the reporter's words
// (Wade111999 on X) with the advice other clients quote after them.
const openRouterHarness403 = `{"error":{"message":"thinkingmachines/inkling-2-small:free is only available on agentic harnesses. Try plugging it into a coding agent or productivity app listed on https://openrouter.ai/apps","code":403}}`

// OpenRouter turning a free model away from a request's app sets nothing
// aside: not the key, whose other models answer as before, nor the model,
// which an agent app OpenRouter lists is served. A key's own 403 still
// rests the key.
func TestOpenRouterHarnessOnlyRestsNothing(t *testing.T) {
	assertGroupError(t, http.StatusForbidden, openRouterHarness403, false)
}
