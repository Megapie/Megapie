package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// passthroughRefusalBody is the ChatGPT backend's 400 in xuanwo's
// screenshot (on X), the message as it reached the Codex app after
// magpie's "Codex: ".
const passthroughRefusalBody = `{"error":{"code":null,"message":"[ObjectParam] [input[2].internal_chat_message_metadata_passthrough.content_token_count] [unknown_parameter] Unknown parameter: 'input[2].internal_chat_message_metadata_passthrough.content_token_count'.","param":null,"type":"invalid_request_error"}}`

// passthroughTurn is a Codex turn whose items carry the passthrough with
// the member the backend doesn't know, and one item without a passthrough.
const passthroughTurn = `{"model":"%s","stream":false,"input":[` +
	`{"type":"message","role":"developer","content":[{"type":"input_text","text":"be brief"}],"internal_chat_message_metadata_passthrough":{"turn_id":"t1","content_token_count":[3]}},` +
	`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},` +
	`{"type":"message","role":"user","content":[{"type":"input_text","text":"again"}],"internal_chat_message_metadata_passthrough":{"turn_id":"t2","content_item_kinds":["text"],"content_token_count":[1]}}]}`

func passthroughHas(q []byte, field string) bool {
	for _, it := range gjson.GetBytes(q, "input").Array() {
		if it.Get(passthroughKey + "." + field).Exists() {
			return true
		}
	}
	return false
}

func TestPassthroughMemberRefusalDoesNotDropMetadata(t *testing.T) {
	fresh(t)
	// an OpenAI host, which is sent the passthrough as Codex wrote it
	if err := provider.Save(provider.Provider{ID: "chatgpt", Name: "Codex", Key: "k", Responses: "https://api.openai.com/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent [][]byte
	s := New()
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent = append(sent, b)
		mu.Unlock()
		if passthroughHas(b, "content_token_count") {
			return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
				Body: io.NopCloser(strings.NewReader(passthroughRefusalBody))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"id":"r1","object":"response","status":"completed","output":[{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":5,"output_tokens":2}}`))}, nil
	})}
	ask := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		body := strings.Replace(passthroughTurn, "%s", "chatgpt/m1", 1)
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body)))
		return rec
	}
	if rec := ask(); rec.Code != 400 || rec.Body.String() != passthroughRefusalBody {
		t.Fatalf("first turn: %d %s (asked %d)", rec.Code, rec.Body, len(sent))
	}
	if len(sent) != 1 || !passthroughHas(sent[0], "content_token_count") {
		t.Fatalf("asked %d times: %s", len(sent), sent)
	}
	original := sent[0]
	if gjson.GetBytes(original, "input.0."+passthroughKey+".turn_id").String() != "t1" ||
		gjson.GetBytes(original, "input.2."+passthroughKey+".content_item_kinds.0").String() != "text" ||
		gjson.GetBytes(original, "input.#").Int() != 3 || gjson.GetBytes(original, "input.2.content.0.text").String() != "again" {
		t.Fatalf("lost fields: %s", original)
	}
	if rec := ask(); rec.Code != 400 || rec.Body.String() != passthroughRefusalBody || len(sent) != 2 || !passthroughHas(sent[1], "content_token_count") {
		t.Fatalf("next turn: %d, asked %d times", rec.Code, len(sent))
	}
}

const passthroughKey = "internal_chat_message_metadata_passthrough"
