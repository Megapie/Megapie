package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const bodyArrivalError = `{"error":{"message":"The request body did not arrive in time.","type":"invalid_request_error","code":"invalid_request","param":null}}`

func TestBodyArrivalTimeoutPassing(t *testing.T) {
	for _, body := range []string{bodyArrivalError, bodyArrivalError[:len(bodyArrivalError)-1], `{"error":{"code":"invalid_request","message":"Invalid prompt: The request body did not arrive in time."}}`, "The request body did not arrive in time."} {
		for _, code := range []int{400, 422} {
			checkErrorOutput(t, code, []byte(body))
		}
	}
}

func TestBodyArrivalTimeoutDoesNotRetry(t *testing.T) {
	for _, model := range []string{"a/m", "auto/m"} {
		for _, tc := range []struct {
			name    string
			replies []reply
			code    int
			calls   int
		}{
			{"recovers", []reply{{400, "", bodyArrivalError}, {200, "", chatOK}}, 400, 1},
			{"bounded", []reply{{400, "", bodyArrivalError}}, 400, 1},
			{"invalid request", []reply{{400, "", `{"error":{"code":"invalid_request","message":"messages: field required"}}`}}, 400, 1},
		} {
			t.Run(tc.name+"/"+model, func(t *testing.T) {
				fresh(t)
				up := &scripted{replies: tc.replies}
				scriptedOn(t, "a", provider.Chat, up)
				if model == "auto/m" {
					scriptedOn(t, "b", provider.Chat, &scripted{replies: []reply{{200, "", chatOK}}})
					orderedTestGroup(t, "m", "a/m", "b/m")
				}
				code, body := postAs(t, New(), "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
				if code != tc.code || up.n != tc.calls {
					t.Fatalf("status %d after %d calls, want %d after %d: %s", code, up.n, tc.code, tc.calls, body)
				}
				if body != tc.replies[0].body {
					t.Fatalf("changed error: %s", body)
				}
			})
		}
	}
}

func TestBodyArrivalTimeoutFromMessages(t *testing.T) {
	fresh(t)
	up := &scripted{replies: []reply{
		{400, "", bodyArrivalError},
		{200, "", `{"id":"msg-ok","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`},
	}}
	scriptedOn(t, "a", provider.Anthropic, up)
	code, body := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || up.n != 1 || !strings.Contains(body, "did not arrive") {
		t.Fatalf("status %d after %d calls, want a reply after 2 calls: %s", code, up.n, body)
	}
}
