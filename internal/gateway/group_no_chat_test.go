package gateway

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A model whose name says speech but that its provider lists among its chat
// models (MiMo's TTS answers in chat) stays a group's chat member.
func TestChatGroupKeepsListedModelsNamedForAudio(t *testing.T) {
	fresh(t)
	v := &modelsAsked{}
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "mimo", Name: "MiMo", Key: "k", Chat: up.URL + "/v1", Models: []string{"mimo-v2-tts"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "say", Name: "say", Members: []string{"mimo/mimo-v2-tts"}}); err != nil {
		t.Fatal(err)
	}
	if code, body := postAs(t, New(), "", `{"model":"group/say","messages":[{"role":"user","content":"hi"}]}`); code != 200 || !slices.Equal(v.models(), []string{"mimo-v2-tts"}) {
		t.Fatalf("%d %s, asked %v", code, body, v.models())
	}
}
