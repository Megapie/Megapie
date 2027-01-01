package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// keyedOpenAI saves a provider with one key, as the user has it, and is
// that key as a candidate.
func keyedOpenAI(t *testing.T) candidate {
	t.Helper()
	p := provider.Provider{ID: "openai", Name: "OpenAI", Key: "sk-x", Chat: "http://127.0.0.1:1/v1", Models: []string{"gpt-x"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return candidate{p: p, model: "gpt-x", rest: "openai"}
}
