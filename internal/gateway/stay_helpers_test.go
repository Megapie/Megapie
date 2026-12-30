package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// stayUpstreams saves a provider for each sealer, by its name, its key
// "k-<name>", all serving model m over the Responses API.
func stayUpstreams(t *testing.T, ups ...*sealer) {
	t.Helper()
	for _, u := range ups {
		up := httptest.NewServer(http.Handler(u))
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: u.name, Name: strings.ToUpper(u.name), Key: "k-" + u.name, Models: []string{"m"}, Responses: up.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
}

func stayGroup(t *testing.T, g provider.Group) {
	t.Helper()
	g.Name = g.ID
	if err := provider.SaveGroup(g); err != nil {
		t.Fatal(err)
	}
}

// rUser, rCalled and rSeal are the items of a Responses input.
func rUser(text string) string {
	return `{"type":"message","role":"user","content":[{"type":"input_text","text":` + quote(text) + `}]}`
}

func rCalled(id string) string {
	return `{"type":"function_call","call_id":"` + id + `","name":"bash","arguments":"{}"},{"type":"function_call_output","call_id":"` + id + `","output":"ok"}`
}

func rSeal(by string) string {
	return `{"type":"reasoning","id":"rs_` + by + `","summary":[],"encrypted_content":"sealed-by-` + by + `"}`
}

// stayAsk posts a Responses request to group/r in session, system its
// instructions, and gives the provider that answered.
func stayAsk(t *testing.T, s *Server, session, system string, items ...string) (string, Route) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"group/r","stream":true,"instructions":`+quote(system)+`,"input":[`+join(items...)+`]}`))
	req.Header.Set("session_id", session)
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	_, who, _ := strings.Cut(rec.Body.String(), `"from `)
	who, _, _ = strings.Cut(who, `"`)
	return who, lastRoute(s)
}

const piPreamble = "You are an expert coding assistant operating inside pi."
