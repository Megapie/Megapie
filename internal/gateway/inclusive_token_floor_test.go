package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func TestInclusiveTokenFloorWords(t *testing.T) {
	for message, want := range map[string]int{
		`Invalid 'max_output_tokens': must be greater than or equal to 16, got 1`: 16,
		`max_tokens must be greater than or equal to 16`:                          16,
		`MAX_COMPLETION_TOKENS must be GREATER THAN OR EQUAL TO 16`:               16,
		`max_tokens must be greater than 16`:                                      17,
		`max_tokens must be greater than or equal to 1024`:                        1024,
		`max_tokens must be greater than or equal to 1025`:                        0,
		`max_tokens must be greater than or equal to -1`:                          0,
		`messages must be greater than or equal to 16`:                            0,
	} {
		if got := tokenFloor([]byte(message)); got != want {
			t.Errorf("%s: floor=%d, want %d", message, got, want)
		}
	}
}

func TestInclusiveTokenFloorIsReturnedToTheCaller(t *testing.T) {
	for _, client := range []struct {
		path string
		body string
	}{
		{"/v1/responses", `{"model":"relay/m1","max_output_tokens":%d,"input":"hi"}`},
		{"/v1/chat/completions", `{"model":"relay/m1","max_tokens":%d,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"relay/m1","max_tokens":%d,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(client.path, func(t *testing.T) {
			fresh(t)
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "fixture", Responses: "https://relay.test/v1", Models: []string{"m1"}}); err != nil {
				t.Fatal(err)
			}
			var asked []int64
			stubborn := false
			s := New()
			s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "relay.test" || r.URL.Path != "/v1/responses" {
					t.Errorf("probe reached %s, want configured Responses endpoint", r.URL)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				n := gjson.GetBytes(body, "max_output_tokens").Int()
				asked = append(asked, n)
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				if stubborn || n < 16 {
					rec.WriteHeader(http.StatusBadRequest)
					io.WriteString(rec, `{"error":{"message":"Invalid 'max_output_tokens': must be greater than or equal to 16, got 1","type":"invalid_request_error"}}`)
				} else if gjson.GetBytes(body, "stream").Bool() {
					rec.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(rec, sse(
						`data: {"type":"response.created","response":{"id":"r1","model":"m1"}}`,
						`data: {"type":"response.output_text.delta","delta":"ok"}`,
						`data: {"type":"response.completed","response":{"id":"r1","model":"m1","status":"completed","usage":{"input_tokens":7,"output_tokens":1}}}`))
				} else {
					io.WriteString(rec, `{"id":"r1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":7,"output_tokens":1}}`)
				}
				return rec.Result(), nil
			})}
			for _, tokens := range []int{1, 32} {
				asked = nil
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, client.path, strings.NewReader(fmt.Sprintf(client.body, tokens))))
				if tokens == 1 {
					checkReply(t, rec.Code, rec.Body.String(), 400, "greater than or equal to 16")
					if len(asked) != 1 || asked[0] != 1 {
						t.Fatalf("probe sent %v, want [1]", asked)
					}
				} else {
					checkReply(t, rec.Code, rec.Body.String(), 200, "ok")
				}
				if tokens == 32 && (len(asked) != 1 || asked[0] != 32) {
					t.Errorf("the client's larger limit became %v, want [32]", asked)
				}
			}
			asked, stubborn = nil, true
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, client.path, strings.NewReader(fmt.Sprintf(client.body, 1))))
			if rec.Code != http.StatusBadRequest || len(asked) != 1 || asked[0] != 1 || !strings.Contains(rec.Body.String(), "greater than or equal to 16") {
				t.Errorf("a stubborn vendor got status %d after %v tokens, want 400 after [1]", rec.Code, asked)
			}
		})
	}
}
