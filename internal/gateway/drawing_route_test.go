package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func drawingRelay(t *testing.T, id string, imageIDs ...string) *easel {
	t.Helper()
	e := &easel{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"resp-test","object":"response","status":"completed","model":"text","output":[{"type":"message","id":"msg-test","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		e.ServeHTTP(w, r)
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: id, Responses: up.URL + "/v1", Key: "key"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	models := []catalog.Model{{ID: "text"}}
	for _, model := range imageIDs {
		models = append(models, catalog.Model{ID: model, Draws: true})
	}
	if err := catalog.SaveLive(id, p.Responses, models); err != nil {
		t.Fatal(err)
	}
	return e
}

func drawingMainTurn(t *testing.T, s *Server, model, session, turn, kind, token string) {
	t.Helper()
	w := drawingTurnResponse(t, s, model, session, turn, kind, token)
	if w.Code != 200 {
		t.Fatalf("main turn: %d %s", w.Code, w.Body.String())
	}
}

func drawingTurnResponse(t *testing.T, s *Server, model, session, turn, kind, token string) *httptest.ResponseRecorder {
	t.Helper()
	metadata, _ := json.Marshal(map[string]string{"turn_id": turn, "thread_source": "user"})
	body, _ := json.Marshal(map[string]any{"model": model, "input": "hi", "client_metadata": map[string]string{"x-codex-turn-metadata": string(metadata)}})
	r := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "codex")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("session-id", session)
	if kind == "luna_reserve" {
		r.Header.Set("x-openai-codex-luna-reserve", "1")
	} else if kind != "" {
		r.Header.Set("x-openai-subagent", kind)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func drawingToolCall(t *testing.T, s *Server, path, model, session, turn, token string) (int, imagesAnswer, string) {
	t.Helper()
	body := map[string]any{"model": model, "prompt": "a MegaPie"}
	if path == "/v1/images/edits" {
		body["image"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}
	encoded, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(encoded)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "codex")
	r.Header.Set("Authorization", "Bearer "+token)
	if session != "" {
		r.Header.Set("session-id", session)
	}
	if turn != "" {
		r.Header.Set("x-codex-image-turn-id", turn)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var answer imagesAnswer
	json.Unmarshal(w.Body.Bytes(), &answer)
	return w.Code, answer, w.Body.String()
}

func TestCodexDrawingFollowsItsTurnProvider(t *testing.T) {
	fresh(t)
	other := drawingRelay(t, "other", "gpt-image-2")
	main := drawingRelay(t, "main", "gpt-image-2", "gpt-image-next")
	s := New()
	drawingMainTurn(t, s, "main/text", "session-a", "turn-a", "", "magpie-codex")
	drawingMainTurn(t, s, "other/text", "session-b", "turn-b", "", "magpie-codex")
	drawingMainTurn(t, s, "other/text", "session-a", "turn-a", "review", "magpie-codex")
	for _, test := range []struct{ path, model string }{
		{"/v1/images/generations", "gpt-image-2"},
		{"/v1/images/edits", "gpt-image-2"},
		{"/v1/images/generations", "gpt-image-next"},
	} {
		code, answer, raw := drawingToolCall(t, s, test.path, test.model, "", "turn-a", "magpie-codex")
		if code != 200 || answer.Model != "main/"+test.model {
			t.Fatalf("%s %s: %d %s", test.path, test.model, code, raw)
		}
	}
	if len(other.got("/v1/images/generations")) != 0 || len(main.got("/v1/images/edits")) != 1 {
		t.Fatal("used another session or background request's provider")
	}
	code, answer, raw := drawingToolCall(t, s, "/v1/images/generations", "gpt-image-2", "session-a", "unknown-turn", "magpie-codex")
	if code != 200 || answer.Model != "other/gpt-image-2" || len(other.got("/v1/images/generations")) != 1 {
		t.Fatalf("unknown turn borrowed the session's provider: %d %s", code, raw)
	}
	code, answer, raw = drawingToolCall(t, s, "/v1/images/generations", "gpt-image-2", "session-a", "", "magpie-codex")
	if code != 200 || answer.Model != "main/gpt-image-2" {
		t.Fatalf("session fallback: %d %s", code, raw)
	}
	drawingMainTurn(t, s, "other/text", "session-a", "turn-a-next", "", "magpie-codex")
	code, answer, raw = drawingToolCall(t, s, "/v1/images/generations", "gpt-image-2", "", "turn-a-next", "magpie-codex")
	if code != 200 || answer.Model != "other/gpt-image-2" {
		t.Fatalf("changed main model: %d %s", code, raw)
	}
	code, answer, raw = drawingToolCall(t, s, "/v1/images/generations", "gpt-image-2", "", "turn-a", "magpie-codex")
	if code != 200 || answer.Model != "main/gpt-image-2" {
		t.Fatalf("an earlier turn changed providers: %d %s", code, raw)
	}
}

func TestCodexDrawingConcurrentTurns(t *testing.T) {
	fresh(t)
	drawingRelay(t, "first", "gpt-image-2")
	drawingRelay(t, "second", "gpt-image-2")
	server := New()
	var turns sync.WaitGroup
	for index := range 12 {
		turns.Add(1)
		go func() {
			defer turns.Done()
			selected := []string{"first", "second"}[index%2]
			drawingMainTurn(t, server, selected+"/text", fmt.Sprintf("session-%d", index), fmt.Sprintf("turn-%d", index), "", "magpie-codex")
		}()
	}
	turns.Wait()
	for index := range 12 {
		turns.Add(1)
		go func() {
			defer turns.Done()
			selected := []string{"first", "second"}[index%2]
			code, answer, raw := drawingToolCall(t, server, "/v1/images/generations", "gpt-image-2", "", fmt.Sprintf("turn-%d", index), "magpie-codex")
			if code != 200 || answer.Model != selected+"/gpt-image-2" {
				t.Errorf("turn %d: %d %s", index, code, raw)
			}
		}()
	}
	turns.Wait()
}

func TestCodexDrawingFollowsLunaReserveTurn(t *testing.T) {
	fresh(t)
	drawingRelay(t, "other", "gpt-image-2")
	drawingRelay(t, "main", "gpt-image-2")
	server := New()
	drawingMainTurn(t, server, "main/text", "session", "turn", "luna_reserve", "magpie-codex")
	code, answer, raw := drawingToolCall(t, server, "/v1/images/generations", "gpt-image-2", "", "turn", "magpie-codex")
	if code != 200 || answer.Model != "main/gpt-image-2" {
		t.Fatalf("reserve turn: %d %s", code, raw)
	}
}

func TestCodexDrawingCallerIsolation(t *testing.T) {
	fresh(t)
	other := drawingRelay(t, "other", "gpt-image-2")
	main := drawingRelay(t, "main", "gpt-image-2")
	keys, secrets := newCaller(t, "First", "Second")
	s := New()
	drawingMainTurn(t, s, "main/text", "session", "turn", "", secrets[0])
	if got := lastRoute(s).imageCaller; !strings.HasSuffix(got, keys[0].ID) {
		t.Fatalf("main caller scope = %q, want key %s (LAN=%v)", got, keys[0].ID, settings.Load().LAN)
	}
	const path = "/v1/images/generations"
	check := func(index int, want string) {
		t.Helper()
		code, answer, raw := drawingToolCall(t, s, path, "gpt-image-2", "session", "turn", secrets[index])
		if code != 200 || answer.Model != want {
			t.Fatalf("caller %d: %d %s", index, code, raw)
		}
	}
	check(0, "main/gpt-image-2")
	check(1, "other/gpt-image-2")
	drawingMainTurn(t, s, "other/text", "session", "turn", "", secrets[1])
	check(0, "main/gpt-image-2")
	if len(main.got(path)) != 2 || len(other.got(path)) != 1 {
		t.Fatalf("requests to main=%v other=%v", main.got(path), other.got(path))
	}
}

func TestCodexDrawingReturnsTurnProviderFailure(t *testing.T) {
	fresh(t)
	other := drawingRelay(t, "other", "gpt-image-2")
	main := drawingRelay(t, "main", "gpt-image-2")
	p, err := provider.Find("main")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "wrong"
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	s := New()
	drawingMainTurn(t, s, "main/text", "session", "turn", "", "magpie-codex")
	code, _, raw := drawingToolCall(t, s, "/v1/images/generations", "gpt-image-2", "", "turn", "magpie-codex")
	if code != 401 || len(main.got("/v1/images/generations")) != 1 || len(other.got("/v1/images/generations")) != 0 {
		t.Fatalf("image failure retried: %d %s", code, raw)
	}
}

func TestCodexDrawingFollowsActualGroupMember(t *testing.T) {
	fresh(t)
	first := &easel{}
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"busy"}}`)
			return
		}
		first.ServeHTTP(w, r)
	}))
	defer failed.Close()
	p := provider.Provider{ID: "first", Name: "First", Responses: failed.URL + "/v1", Key: "key"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Responses, []catalog.Model{{ID: "text"}, {ID: "gpt-image-2", Draws: true}}); err != nil {
		t.Fatal(err)
	}
	second := drawingRelay(t, "second", "gpt-image-2")
	orderedTestGroup(t, "text", "first/text", "second/text")
	server := New()
	w := drawingTurnResponse(t, server, "group/auto-text", "session", "failed-turn", "", "magpie-codex")
	if w.Code != 429 || w.Body.String() != `{"error":{"message":"busy"}}` {
		t.Fatalf("main turn: %d %s", w.Code, w.Body)
	}
	if tried := lastRoute(server).Tries; len(tried) != 1 || tried[0].ID != "first" || tried[0].Status != 429 || tried[0].Rest != nil {
		t.Fatalf("refusal: %+v", tried)
	}
	orderedTestGroup(t, "text", "second/text", "first/text")
	drawingMainTurn(t, server, "group/auto-text", "session", "turn", "", "magpie-codex")
	tries := lastRoute(server).Tries
	if len(tries) != 1 || tries[0].ID != "second" || tries[0].Status != 200 {
		t.Fatalf("main turn attempts: %+v", tries)
	}
	code, answer, raw := drawingToolCall(t, server, "/v1/images/generations", "gpt-image-2", "", "turn", "magpie-codex")
	if code != 200 || answer.Model != "second/gpt-image-2" || len(first.got("/v1/images/generations")) != 0 || len(second.got("/v1/images/generations")) != 1 {
		t.Fatalf("group member: %d %s", code, raw)
	}
	secondProvider, err := provider.Find("second")
	if err != nil {
		t.Fatal(err)
	}
	secondProvider.Off = true
	if err := provider.Save(*secondProvider); err != nil {
		t.Fatal(err)
	}
	code, answer, raw = drawingToolCall(t, server, "/v1/images/generations", "gpt-image-2", "", "turn", "magpie-codex")
	if code != 200 || answer.Model != "first/gpt-image-2" || len(first.got("/v1/images/generations")) != 1 || len(second.got("/v1/images/generations")) != 1 {
		t.Fatalf("disabled preferred provider: %d %s", code, raw)
	}
}

func TestDrawingTurnMetadata(t *testing.T) {
	for _, id := range []string{strings.Repeat("x", 129), "turn\nother", "turn\tother"} {
		if got := drawingTurnID(id); got != "" {
			t.Fatalf("accepted invalid turn ID %q", got)
		}
	}
	if got := drawingTurnID(" turn "); got != "turn" {
		t.Fatalf("turn ID = %q", got)
	}
	for _, body := range []string{
		`{"client_metadata":{"x-codex-turn-metadata":"{\"turn_id\":\"turn\"}"}}`,
		`{"client_metadata":{"x-codex-turn-metadata":{"turn_id":"turn"}}}`,
		`{"client_metadata":{"turn_id":"turn"}}`,
	} {
		if metadata := requestSessionMetadata(http.Header{}, []byte(body)); metadata.Turn != "turn" {
			t.Fatalf("%s: %+v", body, metadata)
		}
	}
	header := http.Header{}
	header.Set("x-codex-turn-metadata", `{"turn_id":"turn"}`)
	if metadata := requestSessionMetadata(header, nil); metadata.Turn != "turn" {
		t.Fatal(metadata)
	}
	header.Set("x-codex-turn-metadata", `{"turn_id":"header-turn","thread_source":"thread_title","parent_thread_id":"parent"}`)
	metadata := requestSessionMetadata(header, []byte(`{"client_metadata":{"turn_id":"body-turn"}}`))
	if metadata.Turn != "body-turn" || metadata.Source != "thread_title" || metadata.Parent != "parent" {
		t.Fatalf("projected turn lost header metadata: %+v", metadata)
	}
	encoded, err := json.Marshal(Route{imageTurn: "private-turn", imageCaller: "private-caller", imageProvider: "private-provider"})
	if err != nil || strings.Contains(string(encoded), "private-") {
		t.Fatalf("private routing fields exposed: %s %v", encoded, err)
	}
}

func TestCodexDrawingUsesSelectedImageGroup(t *testing.T) {
	fresh(t)
	chat := drawingRelay(t, "chat", "gpt-image-2")
	pix := drawingRelay(t, "pix", "gpt-image-2")
	other := drawingRelay(t, "other", "gpt-image-2")
	orderedTestGroup(t, "text", "chat/text")
	orderedTestGroup(t, "gpt-image-2", "pix/gpt-image-2")
	s := New()
	drawingMainTurn(t, s, "group/auto-text", "session", "turn", "", "magpie-codex")
	const path = "/v1/images/generations"
	code, answer, raw := drawingToolCall(t, s, path, "gpt-image-2", "", "turn", "magpie-codex")
	if code != 200 || answer.Model != "pix/gpt-image-2" {
		t.Fatalf("selected image group: %d %s", code, raw)
	}
	code, answer, raw = drawingToolCall(t, s, path, "other/gpt-image-2", "", "turn", "magpie-codex")
	if code != 200 || answer.Model != "other/gpt-image-2" {
		t.Fatalf("explicit provider: %d %s", code, raw)
	}
	if len(chat.got(path)) != 0 || len(other.got(path)) != 1 || len(pix.got(path)) != 1 {
		t.Fatalf("asked chat %v, other %v, pix %v", chat.got(path), other.got(path), pix.got(path))
	}
}

func TestCodexDrawingUnderAnotherAppsName(t *testing.T) {
	fresh(t)
	unrelated := drawingRelay(t, "other", "seedream-9")
	drawingRelay(t, "text-only")
	s := New()
	ask := func(model, turn string) (int, imagesAnswer, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"`+model+`","prompt":"a MegaPie"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("User-Agent", "Lody/1.0")
		r.Header.Set("Authorization", "Bearer MegaPie")
		if turn != "" {
			r.Header.Set("x-codex-image-turn-id", turn)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		var a imagesAnswer
		json.Unmarshal(w.Body.Bytes(), &a)
		return w.Code, a, w.Body.String()
	}
	for _, tc := range []struct{ model, turn string }{
		{"gpt-image-2", "turn"},
		{"gpt-image-2", ""},
		{"gone/gpt-image-2", "turn"},
	} {
		if code, _, raw := ask(tc.model, tc.turn); code != 404 || !strings.Contains(raw, tc.model) {
			t.Fatalf("unavailable model %s, turn %q: %d %s", tc.model, tc.turn, code, raw)
		}
	}
	if got := unrelated.got("/v1/images/generations"); len(got) != 0 {
		t.Fatalf("sent a request for an unavailable model to another model: %v", got)
	}
	drawingRelay(t, "gpt", "gpt-image-2")
	if code, a, raw := ask("gpt-image-2", "turn"); code != 200 || a.Model != "gpt/gpt-image-2" {
		t.Fatalf("a provider that draws it: %d %s", code, raw)
	}
}

// Codex on a model of a Remote magpie draws with its own image tool: the
// tool always asks for a bare gpt-image-2, and it is drawn there, on the
// GPT Image that magpie shares under its own provider's name, whether the
// turn is known or not, with no image model set here (tryanewact on X).
func TestCodexImageToolDrawsOnARemoteMagpie(t *testing.T) {
	fresh(t)
	e := drawingRelay(t, "office", "codex/gpt-image-2")
	p, err := provider.Find("office")
	if err != nil {
		t.Fatal(err)
	}
	remote := *p
	remote.Preset, remote.Chat = provider.RemoteMagpiePreset, remote.Responses
	if err := provider.Save(remote); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("office", remote.Responses, []catalog.Model{{ID: "text"}, {ID: "codex/gpt-image-2", Draws: true}}); err != nil {
		t.Fatal(err)
	}
	if p, err = provider.Find("office"); err != nil || !p.IsRemoteMagpie() {
		t.Fatalf("office: %+v %v", p, err)
	}
	s := New()
	drawingMainTurn(t, s, "office/text", "session", "turn", "", "magpie")
	for _, turn := range []string{"turn", "another"} {
		for _, path := range []string{"/v1/images/generations", "/v1/images/edits"} {
			before := len(e.got(path))
			code, a, raw := drawingToolCall(t, s, path, "gpt-image-2", "session", turn, "magpie")
			if code != 200 || a.Model != "office/codex/gpt-image-2" || len(a.Data) != 1 || a.Data[0].B64 == "" {
				t.Errorf("%s, turn %s: %d %s", path, turn, code, raw)
			}
			if got := e.got(path); len(got) != before+1 || !strings.Contains(got[len(got)-1], "codex/gpt-image-2") {
				t.Errorf("%s, turn %s: the Remote MegaPie was asked %v", path, turn, got[before:])
			}
		}
	}
}
