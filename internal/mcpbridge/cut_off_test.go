package mcpbridge

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A call is answered once: with its reply when all of it came, and with an
// error when the gateway was gone before that, as when MegaPie quits, restarts
// or crashes, however far it had got. One the agent ended isn't answered.
func TestBridgeAnswersACallCutOff(t *testing.T) {
	const (
		event    = "event: message\ndata: "
		progress = event + `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}` + "\n\n"
		question = event + `{"jsonrpc":"2.0","id":2,"method":"elicitation/create","params":{"message":"Go on?"}}` + "\n\n"
		reply    = `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"done"}]}}`
		cut      = "MegaPie stopped before it finished answering"
	)
	for _, c := range []struct {
		name string
		body string // as far as the gateway gets
		then string // what happens then: "" the connection breaks
		want string // the call's answer, "" for none
	}{
		{"in a stream, before the reply", progress, "", cut},
		{"in a stream, after a question", question, "", cut},
		{"in the middle of the reply's event", progress + event + reply[:50], "", cut},
		{"in the middle of a JSON reply", reply[:50], "", cut},
		{"a stream that ends without the reply", progress, "it ends", cut},
		{"after the reply", progress + event + reply + "\n\n", "", `"done"`},
		{"cancelled", progress, "the agent cancels", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasPrefix(c.body, event) {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				io.WriteString(w, c.body)
				w.(http.Flusher).Flush()
				switch c.then {
				case "":
					panic(http.ErrAbortHandler)
				case "the agent cancels":
					<-r.Context().Done()
				}
			}))
			defer srv.Close()
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			go func() {
				serveHub(inR, outW, srv.URL, "codex")
				outW.Close()
			}()
			lines := make(chan string)
			go func() {
				for sc := bufio.NewScanner(outR); sc.Scan(); {
					lines <- sc.Text()
				}
				close(lines)
			}()
			// what the agent is told is all there once its call is over,
			// which stdin ending waits for
			io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"x"}}`+"\n")
			if c.then == "the agent cancels" {
				<-lines
				io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`+"\n")
			}
			inW.Close()
			var answers []string
			for late := time.After(10 * time.Second); lines != nil; {
				select {
				case l, more := <-lines:
					if !more {
						lines = nil
						break
					}
					var m struct{ Method string }
					if err := json.Unmarshal([]byte(l), &m); err != nil {
						t.Errorf("the agent is written %q: %v", l, err)
					} else if m.Method == "" {
						answers = append(answers, l)
					}
				case <-late:
					t.Fatal("the bridge didn't end with its stdin")
				}
			}
			if got := strings.Join(answers, "\n"); (c.want == "") != (got == "") || len(answers) > 1 || !strings.Contains(got, c.want) {
				t.Errorf("the call is answered %q, want %q", got, c.want)
			}
		})
	}
}
