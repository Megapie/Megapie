package gateway

import (
	"strings"
	"testing"
)

// nimScreenedBody is NVIDIA NIM's 422 as its gateway words an error
// (application/problem+json), with the words till on Discord saw after
// magpie's "NVIDIA NIM: ": "input rejected by content safety screening".
const nimScreenedBody = `{"type":"about:blank","title":"Unprocessable Entity","status":422,"detail":"input rejected by content safety screening"}`

func TestNIMContentSafetyScreeningPassesThrough(t *testing.T) {
	assertGroupError(t, 422, nimScreenedBody, true)
	assertGroupError(t, 422, nimScreenedBody, false)
}

// Read from the error's own message, whole, in the shapes a NIM error
// comes in; another 422, or the words quoted elsewhere, is not it.
func TestNIMContentSafetyScreeningIsAPolicyRefusal(t *testing.T) {
	for _, c := range []struct {
		name, body string
		refused    bool
	}{
		{"problem+json", nimScreenedBody, true},
		{"fastapi detail", `{"detail":"input rejected by content safety screening"}`, true},
		{"openai object", `{"error":{"message":"input rejected by content safety screening","type":"invalid_request_error"}}`, true},
		{"error string", `{"error":"Input rejected by content safety screening."}`, true},
		{"other 422", `{"type":"about:blank","title":"Unprocessable Entity","status":422,"detail":"Inference error"}`, false},
		{"validation 422", `{"detail":[{"loc":["body","messages"],"msg":"field required","type":"value_error.missing"}]}`, false},
		{"input echo", `{"detail":[{"loc":["body","metadata"],"type":"dict_type","input":"input rejected by content safety screening"}]}`, false},
		{"longer message", `{"detail":"output rejected by content safety screening"}`, false},
		{"answer quoting it", `{"choices":[{"message":{"role":"assistant","content":"input rejected by content safety screening"}}]}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			note, ok := policyRefusal([]byte(c.body))
			if ok != c.refused {
				t.Fatalf("policyRefusal = %v (%q), want %v", ok, note, c.refused)
			}
			if ok && !strings.Contains(note, "content_safety") {
				t.Fatalf("note %q", note)
			}
		})
	}
}
