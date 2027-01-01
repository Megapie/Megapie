package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// Google's JS SDK calls the Gemini API under /v1 when it is given a gateway's
// address and no version. Each call is answered as the same one under
// /v1beta, by its key's own rules too, and GET /v1/models stays OpenAI's.
func TestGeminiAPIUnderV1(t *testing.T) {
	const ask = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	fresh(t)
	f := &fake{reply: okIn[provider.Chat]}
	keyTestProviders(t, f, &fake{reply: okIn[provider.Chat]})
	keys, secrets := newCaller(t, "Held")
	if _, err := access.Update("aliases-key", access.Change{Key: keys[0].ID, Aliases: map[string]string{"my-model": "plan/m1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"plan/m1"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for _, c := range []struct {
		path, body, want string
		code             int
	}{
		{"models/plan/m1:generateContent", ask, `"candidates"`, 200},
		{"models/plan/m1:streamGenerateContent?alt=sse", ask, `data: {"candidates"`, 200},
		{"models/plan/m1:countTokens", ask, `"totalTokens"`, 200},
		{"interactions", `{"model":"plan/m1","input":"hi"}`, `"status":"completed"`, 200},
		{"models/my-model:generateContent", ask, `"candidates"`, 200},
		{"models/spare/m2:generateContent", ask, "Held", 403},
		{"models/plan/m1:predict", ask, `"error"`, 404},
	} {
		for _, version := range []string{"/v1beta/", "/v1/"} {
			if w := keyDo(h, secrets[0], "POST", version+c.path, c.body); w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
				t.Errorf("POST %s%s: %d %.300s, want %d and %s", version, c.path, w.Code, w.Body, c.code, c.want)
			}
		}
	}
	for _, path := range []string{"/v1/models", "/v1/models/plan/m1"} {
		if w := keyDo(h, secrets[0], "GET", path, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"object"`) {
			t.Errorf("GET %s: %d %.300s", path, w.Code, w.Body)
		}
	}
}
