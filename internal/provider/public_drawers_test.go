package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestPublicCatalogsImageModelsJoinTheList(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/models" {
			if r.Header.Get("Authorization") != "" {
				t.Errorf("the public catalog was sent the key")
			}
			w.Write([]byte(`{"success":true,"data":[
				{"id":"gpt-image-2","name":"GPT Image 2","architecture":{"input_modalities":["text","image"],"output_modalities":["image"]}},
				{"id":"gemini-2.5-flash-image","name":"Gemini","architecture":{"output_modalities":["image"]}},
				{"id":"router","architecture":{"output_modalities":["image"]},"endpoints":["/api/v1/chat/completions"]},
				{"id":"gpt-5","architecture":{"output_modalities":["text"]}}]}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"gpt-5"},{"id":"gemini-2.5-flash-image"}]}`))
	}))
	defer server.Close()
	old := catalog.PublicCatalogs
	catalog.PublicCatalogs = map[string]string{"127.0.0.1": server.URL + "/api/v1/models"}
	t.Cleanup(func() { catalog.PublicCatalogs = old })

	p := Provider{ID: "hub", Chat: server.URL + "/v1", Key: "k"}
	chat, err := p.Fetch(context.Background())
	if err != nil || len(chat) != 1 || chat[0].ID != "gpt-5" {
		t.Fatalf("chat models %+v, %v", chat, err)
	}
	var ids []string
	for _, m := range catalog.LiveDrawers("hub") {
		ids = append(ids, m.ID)
		if m.ID == "gpt-image-2" && (m.Name != "GPT Image 2" || !m.Images || m.Price != nil) {
			t.Errorf("gpt-image-2 kept as %+v", m)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"gemini-2.5-flash-image", "gpt-image-2"}) {
		t.Fatalf("drawers %v", ids)
	}
}
