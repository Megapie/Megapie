package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// sealedWorkerMessage is what Codex (codex-rs protocol.rs,
// InterAgentCommunication::to_model_input_item) puts in its lead's input
// when a subagent on one of Codex's own models sends it a message with
// send_message: the ChatGPT backend sealed the call's arguments, so the
// message goes as encrypted_content, under a plain header.
const sealedWorkerMessage = `{"type":"agent_message","author":"/root/worker","recipient":"/root","content":[{"type":"input_text","text":"Message Type: MESSAGE\nTask name: /root\nSender: /root/worker\nPayload:\n"},{"type":"encrypted_content","encrypted_content":"gAAAAATest_worker_message=="}]}`

// plainTask is a lead's spawn_agent message as Codex hands it to a subagent
// when magpie served the lead: plain text, encrypted_function_args [].
const plainTask = `{"type":"agent_message","author":"/root","recipient":"/root/helper","content":[{"type":"input_text","text":"read the README"}]}`

// chatRecorded is a Chat Completions provider (an API key on an
// OpenAI-compatible endpoint, laacmilan's "token"), keeping every request.
type chatRecorded struct {
	mu  sync.Mutex
	got []string
}

func (f *chatRecorded) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

func chatRecordedOn(t *testing.T, id, model string) *chatRecorded {
	t.Helper()
	f := &chatRecorded{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.got = append(f.got, string(b))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\n"+
			"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "k", Chat: up.URL + "/v1", Models: []string{model}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestUnreadableSealedMessageStopsBeforeDispatch(t *testing.T) {
	for _, tc := range []struct{ name, session, parent, prefix string }{
		{"lead", "lead-1", "", leadAsk},
		{"subagent", "helper-1", "lead-1", plainTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var native int
			chatgpt(t, func(w http.ResponseWriter, r *http.Request) { io.ReadAll(r.Body); native++ })
			token := chatRecordedOn(t, "token", "gpt-6.1-sol")
			s := New()
			if rec := codexSubTurn(s, "token/gpt-6.1-sol", "lead-1", "", leadAsk); rec.Code != 200 {
				t.Fatalf("first turn: %d %s", rec.Code, rec.Body.String())
			}
			msg := sealedWorkerMessage
			if tc.parent != "" {
				msg = strings.NewReplacer(`"recipient":"/root"`, `"recipient":"/root/helper"`, `Task name: /root\n`, `Task name: /root/helper\n`).Replace(msg)
			}
			rec := codexSubTurn(s, "token/gpt-6.1-sol", tc.session, tc.parent, tc.prefix+","+msg)
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "sealed agent message") || strings.Contains(rec.Body.String(), "gAAAAA") || len(token.requests()) != 1 || native != 0 {
				t.Fatalf("got %d %s, chat requests %d, native requests %d", rec.Code, rec.Body.String(), len(token.requests()), native)
			}
		})
	}
}

func TestSealedTaskOnAChatProviderStillTurnedAway(t *testing.T) {
	fresh(t)
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) { io.ReadAll(r.Body) })
	token := chatRecordedOn(t, "token", "gpt-6.1-sol")
	s := New()
	if rec := codexSubTurn(s, "token/gpt-6.1-sol", "lead-1", "", leadAsk); rec.Code != 200 {
		t.Fatalf("lead: %d %s", rec.Code, rec.Body.String())
	}
	rec := codexSubTurn(s, "token/gpt-6.1-sol", "worker-1", "lead-1", sealedHandoff)
	if rec.Code != 400 || len(token.requests()) != 1 {
		t.Fatalf("subagent: %d %s (token asked %d times)", rec.Code, rec.Body.String(), len(token.requests()))
	}
	if body := rec.Body.String(); strings.Contains(body, "the lead has since been on") || !strings.Contains(body, "token/gpt-6.1-sol can't") {
		t.Fatalf("the refusal: %s", body)
	}
}
