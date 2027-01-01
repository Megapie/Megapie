package gui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func TestOwnAsksSayWhatTheyAreFor(t *testing.T) {
	sandboxHome(t)
	var mu sync.Mutex
	var uas []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uas = append(uas, r.UserAgent())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var tr []string
		for range 10 {
			tr = append(tr, `"译文"`)
		}
		reply := "[" + strings.Join(tr, ",") + "]"
		if strings.Contains(r.URL.Path, "chat") {
			fmt.Fprint(w, chatReply(reply, "stop"))
			return
		}
		fmt.Fprint(w, chatReply("[]", "stop"))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: up.URL + "/v1", Models: []string{"deepseek-flash"}, Key: "k"}); err != nil {
		t.Fatal(err)
	}
	gw := gateway.New()
	prev := served.Swap(gw)
	t.Cleanup(func() { served.Store(prev) })

	// the Plugins page in Chinese, ten listings to an ask
	var items []string
	for i := range 10 {
		items = append(items, fmt.Sprintf(`{"name":"p%d","text":"Reads file number %d."}`, i, i))
	}
	rec := httptest.NewRecorder()
	Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", "/api/library/market/translate", strings.NewReader(`{"lang":"zh","items":[`+strings.Join(items, ",")+`]}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("translate: %d %s", rec.Code, rec.Body)
	}

	got := ownRequest(t.Context(), gw, "/v1/chat/completions", `{"model":"deepseek/deepseek-flash","messages":[{"role":"user","content":"Hello"}]}`)
	if got.Code != 200 {
		t.Fatalf("own ask: %d %s", got.Code, got.Body)
	}

	rs := gw.Trace(context.Background(), 0, 0).Routes
	kinds := map[string]int{}
	for _, r := range rs {
		if r.Agent != gateway.OwnAgent {
			t.Errorf("an own ask counted as %q, want %q", r.Agent, gateway.OwnAgent)
		}
		kinds[r.Kind]++
	}
	if len(rs) != 1 || kinds[usage.KindTranslate] != 1 {
		t.Fatalf("expected one translation request, got %v", kinds)
	}
	for _, k := range []string{usage.KindTranslate, usage.KindGroupDraft} {
		if p, ok := usage.PurposeKinds()[k]; !ok || p.Name == "" {
			t.Errorf("%s has no name on the row", k)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(uas) != 1 {
		t.Fatalf("asked %d times", len(uas))
	}
	for _, ua := range uas {
		if strings.Contains(ua, "translate") {
			t.Errorf("the vendor was sent the own ask's User-Agent %q", ua)
		}
	}
}
