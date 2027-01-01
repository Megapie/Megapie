package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// Image groups keep the selected providers even when only chat models
// were picked on their provider pages. They stay out of the chat catalog.
func TestImageGroupOfUnpickedImageModelsDraws(t *testing.T) {
	s, e := easeled(t)
	t.Setenv("MAGPIE_PUBLIC_URL", "")

	var brokeAsked atomic.Int32
	broke := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		brokeAsked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(502)
		io.WriteString(w, `{"error":{"message":"upstream error: bad gateway","type":"upstream_error"}}`)
	}))
	t.Cleanup(broke.Close)
	up := httptest.NewServer(e)
	t.Cleanup(up.Close)
	live := []catalog.Model{{ID: "gpt-5.5"}, {ID: "gpt-image-2", Draws: true}}
	// relay: no picks; pix: its chat model picked, as most users have it
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Chat: broke.URL + "/v1", Key: "key"},
		{ID: "pix", Name: "Pix", Chat: up.URL + "/v1", Key: "key", Models: []string{"gpt-5.5"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(p.ID, p.Chat, live); err != nil {
			t.Fatal(err)
		}
	}
	const ref = "group/auto-gpt-image-2"
	orderedTestGroup(t, "gpt-image-2", "relay/gpt-image-2", "pix/gpt-image-2")
	if !GroupDraws(ref) {
		t.Fatalf("%s doesn't draw", ref)
	}
	for _, en := range provider.Catalog() {
		if en.ID == ref || strings.Contains(en.Model, "gpt-image") && en.Provider.ID == "pix" {
			t.Fatalf("an image model is offered to agents: %s (%s)", en.ID, en.Model)
		}
	}

	code, a, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`)
	if code != 502 || brokeAsked.Load() != 1 || !strings.Contains(raw, "bad gateway") || len(e.got("/v1/images/generations")) != 0 {
		t.Fatalf("502: %d %s", code, raw)
	}
	orderedTestGroup(t, "gpt-image-2", "pix/gpt-image-2", "relay/gpt-image-2")
	code, a, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`)
	if code != 200 || a.Model != "pix/gpt-image-2" || brokeAsked.Load() != 1 {
		t.Fatalf("%s: %d %s (first member asked %d)", ref, code, raw, brokeAsked.Load())
	}
	if got := e.got("/v1/images/generations"); len(got) != 1 || !strings.Contains(got[0], `"model":"gpt-image-2"`) {
		t.Fatalf("pix asked %v", got)
	}
	orderedTestGroup(t, "gpt-image-2", "pix/gpt-image-2")
	before := brokeAsked.Load()
	code, a, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`)
	if code != 200 || a.Model != "pix/gpt-image-2" || brokeAsked.Load() != before {
		t.Fatalf("pix alone: %d %s, first member asked %d more times", code, raw, brokeAsked.Load()-before)
	}

	if err := catalog.SaveLive("pix", up.URL+"/v1", []catalog.Model{{ID: "gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	if GroupDraws(ref) {
		t.Fatal("a group whose image model is gone still draws")
	}
}
