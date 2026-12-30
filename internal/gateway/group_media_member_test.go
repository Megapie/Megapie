package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// modelsAsked is a vendor answering every chat but busy on the models in
// busy, keeping which models it was asked for.
type modelsAsked struct {
	mu    sync.Mutex
	asked []string
	busy  map[string]bool
}

func (v *modelsAsked) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &body)
	v.mu.Lock()
	v.asked = append(v.asked, body.Model)
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if v.busy[body.Model] {
		w.WriteHeader(503)
		io.WriteString(w, `{"error":{"message":"the model is busy"}}`)
		return
	}
	io.WriteString(w, `{"id":"x","model":"`+body.Model+`","choices":[{"index":0,"message":{"role":"assistant","content":"from `+body.Model+`"},"finish_reason":"stop"}],`+
		`"usage":{"prompt_tokens":3000,"completion_tokens":5}}`)
}

func (v *modelsAsked) models() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.asked)
}

// What says a member makes images or videos only (provider.MakesOnly), and
// what leaves it a chat model: Gemini's and GPT-5's image models answer in
// chat, and a list that says a model gives text and images keeps it one.
func TestMakesOnlyKinds(t *testing.T) {
	fresh(t)
	p := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:9/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Chat, []catalog.Model{{ID: "veo-4", Films: true}, {ID: "pixel-art", Draws: true, OutputModalities: []string{"image"}},
		{ID: "gemini-3-flash-image", Draws: true, OutputModalities: []string{"text", "image"}}, {ID: "jimeng-4"}, {ID: "plain-draw", Draws: true}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		model   string
		outputs []string
		want    string
	}{
		{"Hy4-Flash", []string{"text"}, ""},
		{"Hy-Image-3.5-preview", nil, provider.KindImage},
		// a plugin's list that marks every output text says nothing of it
		{"Hy-Image-3.5-preview", []string{"text"}, provider.KindImage},
		{"seedance-2-5", nil, provider.KindVideo},
		{"doubao-seedance-2-0-260128", []string{}, provider.KindVideo},
		{"sora-2", nil, provider.KindVideo},
		{"gpt-image-2", nil, provider.KindImage},
		{"gemini-3-flash-image", nil, ""},
		{"gpt-5-image", []string{"text", "image"}, ""},
		{"clip-maker", []string{"video"}, provider.KindVideo},
		{"sketcher", []string{"image"}, provider.KindImage},
		// its fetched row, for a model served as no chat entry
		{"veo-4", nil, provider.KindVideo},
		{"pixel-art", nil, provider.KindImage},
		{"plain-draw", nil, provider.KindImage},
		{"veo-4", []string{}, ""},
		{"deepseek-v4.1-flash", nil, ""},
	} {
		if got := provider.MakesOnly(p, c.model, c.outputs); got != c.want {
			t.Errorf("MakesOnly(%s, %v) = %q, want %q", c.model, c.outputs, got, c.want)
		}
	}
	// the kind the user gave a model is its own
	if err := providertest.SetModelKind(p.ID+"/jimeng-4", provider.KindImage); err != nil {
		t.Fatal(err)
	}
	if got := provider.MakesOnly(p, "jimeng-4", []string{"text"}); got != provider.KindImage {
		t.Errorf("a model the user said draws: %q", got)
	}
}
