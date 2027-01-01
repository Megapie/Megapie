package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// geminiTo is a provider that speaks Gemini and answers reply.
func geminiTo(t *testing.T, reply string) *fake {
	t.Helper()
	fresh(t)
	noRests()
	f := &fake{reply: reply}
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Gemini: up.URL + "/v1beta", Models: []string{"gemini-3.8-flash"}}); err != nil {
		t.Fatal(err)
	}
	return f
}

// A Gemini client's request goes to a Gemini API as the client wrote it,
// asked for one body or streamed: what magpie knows nothing of is the
// client's to say and Google's to read.
func TestGeminiWholeRequestGoesAsWritten(t *testing.T) {
	f := geminiTo(t, sse(
		`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"thinking","thought":true}]}}],"responseId":"r1","modelVersion":"gemini-3.8-flash"}`,
		`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"First "}]}}],"usageMetadata":{"promptTokenCount":30}}`,
		`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"half."}]}},{"index":1,"content":{"role":"model","parts":[{"text":"Other."}]},"finishReason":"STOP"}]}`,
		`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"","thoughtSignature":"c2ln"}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["q"]}}],"usageMetadata":{"promptTokenCount":30,"candidatesTokenCount":4,"cachedContentTokenCount":20,"totalTokenCount":34}}`))
	const ask = `{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://youtu.be/x","mimeType":"video/mp4"},"videoMetadata":{"fps":2}},{"text":"hi"}]}],
		"cachedContent":"cachedContents/abc",
		"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_LOW_AND_ABOVE"}],
		"labels":{"team":"a"},
		"generationConfig":{"maxOutputTokens":100,"candidateCount":2,"seed":7,"thinkingConfig":{"includeThoughts":true}}}`
	var want map[string]any
	if err := json.Unmarshal([]byte(ask), &want); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"streamGenerateContent?alt=sse", "generateContent"} {
		code, said := post(t, "/v1beta/models/fake/gemini-3.8-flash:"+method, ask)
		if code != 200 {
			t.Fatalf("%s: %d %s", method, code, said)
		}
		var sent map[string]any
		if err := json.Unmarshal(f.got, &sent); err != nil {
			t.Fatal(err)
		}
		delete(sent, "model") // which a relay's Gemini API is named
		if !reflect.DeepEqual(sent, want) {
			t.Errorf("%s: the provider was sent %s", method, f.got)
		}
		if method != "generateContent" {
			continue
		}
		for at, want := range map[string]string{
			"candidates.#":                                      "2",
			"candidates.0.content.role":                         "model",
			"candidates.0.content.parts.0.text":                 "thinking",
			"candidates.0.content.parts.1.text":                 "First half.",
			"candidates.0.content.parts.2.thoughtSignature":     "c2ln",
			"candidates.0.finishReason":                         "STOP",
			"candidates.0.groundingMetadata.webSearchQueries.0": "q",
			"candidates.1.content.parts.0.text":                 "Other.",
			"usageMetadata.totalTokenCount":                     "34",
			"responseId":                                        "r1",
		} {
			if got := gjson.Get(said, at).String(); got != want {
				t.Errorf("the reply's %s = %q, want %q: %s", at, got, want, said)
			}
		}
	}
}

// A stream that failed, or stopped short, is a failure to a client that
// asked for one body, never a 200 of what had come.
func TestGeminiWholeReplyCutShort(t *testing.T) {
	const half = `data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"half a sent"}]}}]}`
	for name, c := range map[string]struct {
		reply string
		code  int
		says  string
	}{
		"an error in it": {sse(half, `data: {"error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`), 429, "Resource has been exhausted"},
		"ended short":    {sse(half), 502, "ended before it was complete"},
	} {
		t.Run(name, func(t *testing.T) {
			geminiTo(t, c.reply)
			code, said := post(t, "/v1beta/models/fake/gemini-3.8-flash:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
			if code != c.code || !strings.Contains(said, c.says) || strings.Contains(said, "half a sent") {
				t.Errorf("the client got %d %s, want %d %q", code, said, c.code, c.says)
			}
		})
	}
}
