package gui

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLibraryRemovedSections(t *testing.T) {
	sandboxHome(t)
	h := Handler(nil, nil)
	request := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:52110"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"library", "library?glance=1"} {
		w := request("GET", path)
		var v map[string]json.RawMessage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("library %d %.120s", w.Code, w.Body.String())
		}
		for _, key := range []string{"memory", "hooks", "hookAgents", "foundHooks", "env", "envAgents", "rules", "ruleAgents", "commands", "commandAgents", "subagents", "subagentAgents", "subagentModels", "codexSubagentModel"} {
			if _, ok := v[key]; ok {
				t.Errorf("still listed %s", key)
			}
		}
	}
	for _, path := range []string{"memory", "memory/digest", "library/rtk", "library/bili", "library/bili/settings", "library/ctxmode", "library/check/commands", "library/check/subagents", "library/market/rules", "library/commands/save", "library/projects/subagents", "library/projects/hooks", "library/hooks/save", "library/env/save", "library/subagents/save", "library/rules/save", "library/share/rules", "library/pi", "library/pi/copy", "library/pi/install", "library/pi/remove", "library/market/pi", "library/projects/pi", "library/omp", "library/omp/install", "library/omp/remove"} {
		for _, method := range []string{"GET", "POST"} {
			if got := request(method, path).Code; got != 404 {
				t.Errorf("%s %s returned %d", method, path, got)
			}
		}
	}
}
