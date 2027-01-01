package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// modelscopeNoProvider400 is ModelScope's answer to a model id none of its
// instances serves, as the reporter of #2887's usage.jsonl has it: the
// request itself is fine, and a member that serves the model may answer it.
const modelscopeNoProvider400 = `{"error":{"message":"Model id : deepseek-ai/DeepSeek-V4.1-Flash , has no provider supported"}}`

func TestGroupReturnsModelWithNoProvider(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{400, "", modelscopeNoProvider400}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "ms", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "ms/m", "b/m")
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || body != a.replies[0].body || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %s (ms %d, b %d)", code, body, a.n, b.n)
	}
	r := s.trace.routes[len(s.trace.routes)-1]
	if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Fail != failOther {
		t.Fatalf("tries %+v", r.Tries)
	}
	checkNoAccountPenalty(t, "ms", "ms/m")

	code, body = postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || body != a.replies[0].body || a.n != 2 || b.n != 0 {
		t.Fatalf("next: %d %s (ms %d, b %d)", code, body, a.n, b.n)
	}

	for _, x := range []struct {
		status int
		body   string
	}{
		{400, modelscopeNoProvider400},
		// as magpie tells it on, with the provider's name before, and
		// ModelScope's own invalid_request_error type around it
		{400, `ModelScope: ` + modelscopeNoProvider400},
		{400, `{"error":{"message":"Model id : deepseek-ai/DeepSeek-V4.1-Flash , has no provider supported","type":"invalid_request_error"}}`},
		// Azure OpenAI's error for a deployment its resource has none of
		// (DeploymentNotFound, "The API deployment for this resource does
		// not exist"): a 404 fails over by its status already, a relay's
		// 400 says the words
		{400, `{"error":{"code":"DeploymentNotFound","message":"The API deployment for this resource does not exist. If you created the deployment recently, please wait a few minutes and try again."}}`},
		{400, `{"error":{"message":"Deployment not found for ModelName: gpt-4o"}}`},
		// model_not_found fails over as it did
		{400, `{"error":{"message":"The model gpt-x does not exist","code":"model_not_found"}}`},
		// a request at fault stays the agent's: no member is asked after
		{400, `{"error":{"message":"Invalid parameter: messages.3.content"}}`},
		{400, `{"error":{"message":"messages: field required"}}`},
	} {
		checkErrorOutput(t, x.status, []byte(x.body))
	}
	if !modelRefused(400, []byte(modelscopeNoProvider400)) {
		t.Errorf("modelRefused false: the model wouldn't rest alone on its key")
	}
}

// xjUnknownModel400 is the 400 a relay answers when the channel a request
// landed on doesn't know the model, on and off for hours while the relay's
// other channels serve it: its code is invalid_model, its words Chinese
// ("the upstream doesn't know this model").
const xjUnknownModel400 = `{"error":{"message":"上游不认识这个模型","type":"invalid_request_error","code":"invalid_model","param":null}}`

func TestGroupReturnsUnknownRelayModel(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{400, "", xjUnknownModel400}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "xj", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "xj/m", "b/m")
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || body != a.replies[0].body || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %s (xj %d, b %d)", code, body, a.n, b.n)
	}
	r := s.trace.routes[len(s.trace.routes)-1]
	if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Rest != nil {
		t.Fatalf("unexpected attempts %+v", r.Tries)
	}
	checkNoAccountPenalty(t, "xj", "xj/m")

	for _, body := range []string{
		xjUnknownModel400,
		`{"error":{"message":"bad request","code":"invalid_model"}}`,
		`{"error":{"message":"上游不认识这个模型"}}`,
		`{"error":{"message":"无法识别的模型：claude-x"}}`,
		`{"error":{"message":"模型无法识别"}}`,
		// a request at fault stays the agent's
		`{"error":{"message":"无法识别的参数：messages.3.content"}}`,
	} {
		checkErrorOutput(t, 400, []byte(body))
	}
	if !modelRefused(400, []byte(xjUnknownModel400)) {
		t.Errorf("modelRefused false: the model wouldn't rest alone on its key")
	}
}
