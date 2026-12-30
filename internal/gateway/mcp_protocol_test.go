package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type mcpReply struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct{ Name string }
		Tools           []struct {
			Name        string
			InputSchema struct {
				Required []string
			}
		}
		Content []struct{ Type, Text string }
		IsError bool
	}
	Error *struct {
		Code    int
		Message string
	}
}

func readMCP(t *testing.T, w *httptest.ResponseRecorder) mcpReply {
	t.Helper()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %s: %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	var m mcpReply
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("%v: %s", err, w.Body.String())
	}
	return m
}

const toolsList = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

func toolsCall(name, args string) string {
	return `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}
