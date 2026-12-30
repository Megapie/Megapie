package gateway

import (
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func unknownEyed(t *testing.T) (*Server, *eyeUp) {
	t.Helper()
	s, u := eyed(t)
	p, err := provider.Find("probe")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("probe", p.Chat, []catalog.Model{
		{ID: "text"},
		{ID: "eye", Images: true, ImageInput: imageInputBool(true)},
	}); err != nil {
		t.Fatal(err)
	}
	return s, u
}

func TestModelNotKnownToSeeReceivesTheOriginalImage(t *testing.T) {
	s, u := unknownEyed(t)
	cases := []struct{ path, body string }{
		{"/v1/responses", `{"model":"probe/text","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}]}]}`},
		{CodexPath + "/responses", `{"model":"probe/text","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"https://example.com/a.png"}]}]}`},
		{"/v1/chat/completions", `{"model":"probe/text","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8="}}]}]}`},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		if rec.Code != 200 {
			t.Errorf("%s: %d %s", tc.path, rec.Code, rec.Body.String())
		}
	}
	got := u.sent("text")
	if len(got) != len(cases) {
		t.Fatalf("text model sent %d requests, want %d", len(got), len(cases))
	}
	for i, b := range got {
		want := "aGVsbG8="
		if strings.Contains(cases[i].body, "https://") {
			want = "https://example.com/a.png"
		}
		if !strings.Contains(b, want) || strings.Contains(b, "HELLO") {
			t.Errorf("%s: text model was sent %s", cases[i].path, b)
		}
	}
	if n := len(u.sent("eye")); n != 0 {
		t.Fatalf("unexpected image requests to another model: %d", n)
	}
}

func TestModelNotKnownToSeeToolAndGroupImages(t *testing.T) {
	s, u := unknownEyed(t)
	body := `{"model":"probe/text","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"open a.png"}]},{"type":"function_call","call_id":"call_1","name":"view_image","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"a.png"},{"type":"input_image","image_url":"data:image/png;base64,dG9vbA=="}]}]}`
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("tool image: %d %s", rec.Code, rec.Body.String())
	}
	if got := u.sent("text"); len(got) != 1 || strings.Contains(got[0], "HELLO") || !strings.Contains(got[0], "dG9vbA==") {
		t.Fatalf("tool image: text model was sent %v", got)
	}
	if err := provider.SaveGroup(provider.Group{Name: "Mixed", Members: []string{"probe/text", "probe/eye"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	code, out := postAs(t, s, "", `{"model":"group/mixed","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,Z3JvdXA="}}]}]}`)
	if code != 200 {
		t.Fatalf("group: %d %s", code, out)
	}
	if got := u.sent("text"); len(got) != 1 {
		t.Fatalf("unknown member received the group image: %v", got)
	}
	if got := u.sent("eye"); len(got) != 1 || !strings.Contains(got[0], "Z3JvdXA=") {
		t.Fatalf("image-capable member got %v", got)
	}
}

func TestNativeImageHasOneRoute(t *testing.T) {
	s, _ := unknownEyed(t)
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(`{"model":"probe/text","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}]}]}`))
	req.Header.Set("session_id", "s-1")
	req.Header.Set("User-Agent", "codex_cli_rs/0.50.0")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	routes := s.Trace(t.Context(), 0, 0).Routes
	if len(routes) != 1 || routes[0].Model != "probe/text" || routes[0].Session == "" || len(routes[0].Tries) != 1 || routes[0].Status != 200 {
		t.Fatalf("routes: %+v", routes)
	}
}

func TestNativeImageInputSelection(t *testing.T) {
	s, u := unknownEyed(t)
	p, err := provider.Find("probe")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("probe", p.Chat, []catalog.Model{
		{ID: "text"},
		{ID: "flat", ImageInput: imageInputBool(false)},
		{ID: "eye", Images: true, ImageInput: imageInputBool(true)},
	}); err != nil {
		t.Fatal(err)
	}
	p.Models = append(p.Models, "flat")
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	for _, g := range []provider.Group{
		{Name: "Unknown", Members: []string{"probe/text", "probe/eye"}, Routing: provider.Ordered},
		{Name: "Flat", Members: []string{"probe/flat", "probe/eye"}, Routing: provider.Ordered},
	} {
		if err := provider.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	img := 0
	src := func() string {
		img++
		return fmt.Sprintf("data:image/png;base64,%s", base64.StdEncoding.EncodeToString([]byte(fmt.Sprint("img", img))))
	}
	bodies := map[string]func(model string) (string, string){
		"responses": func(m string) (string, string) {
			return "/v1/responses", `{"model":"` + m + `","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"` + src() + `"}]}]}`
		},
		"codex": func(m string) (string, string) {
			return CodexPath + "/responses", `{"model":"` + m + `","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"` + src() + `"}]}]}`
		},
		"chat": func(m string) (string, string) {
			return "/v1/chat/completions", `{"model":"` + m + `","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"` + src() + `"}}]}]}`
		},
		"anthropic": func(m string) (string, string) {
			u := src()
			_, data, _ := strings.Cut(u, ",")
			return "/v1/messages", `{"model":"` + m + `","max_tokens":100,"messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + data + `"}}]}]}`
		},
	}
	for _, tc := range []struct {
		model, target string
		status        int
	}{
		{"probe/text", "text", 200}, {"probe/flat", "", 400},
		{"group/unknown", "eye", 200}, {"group/flat", "eye", 200},
	} {
		for name, body := range bodies {
			path, b := body(tc.model)
			before := map[string]int{}
			for _, id := range []string{"text", "eye", "flat"} {
				before[id] = len(u.sent(id))
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(b)))
			if rec.Code != tc.status {
				t.Fatalf("%s %s: %d %s", tc.model, name, rec.Code, rec.Body)
			}
			for id, start := range before {
				got := u.sent(id)[start:]
				if id != tc.target {
					if len(got) != 0 {
						t.Errorf("%s %s: unexpected request to %s: %v", tc.model, name, id, got)
					}
					continue
				}
				want := base64.StdEncoding.EncodeToString([]byte(fmt.Sprint("img", img)))
				if len(got) != 1 || !strings.Contains(got[0], want) {
					t.Errorf("%s %s: %s got %v, want image %s once", tc.model, name, id, got, want)
				}
			}
		}
	}
}
