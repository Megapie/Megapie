package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestSaveKeepsRateRestOffForEveryKind(t *testing.T) {
	home := sandboxHome(t)
	codexSignIn(t, home)
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	ds, err := provider.FromPreset("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	ds.Key, ds.RateRestOff = "sk-ds", true
	if err := provider.Save(ds); err != nil {
		t.Fatal(err)
	}
	cx, err := provider.Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	q := *cx
	q.RateRestOff = true
	if err := provider.Save(q); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[string]string{
		"deepseek": `{"id":"deepseek","from":"deepseek","name":"DeepSeek","preset":"deepseek","key":"","chat":"` + ds.Chat + `","models":[],"headers":{},"proxy":""}`,
		"codex":    `{"id":"codex","models":[],"noModels":false,"unlisted":false,"fallback":[],"proxy":"","accountProxies":{},"priceRate":0.8,"modelPrefs":{}}`,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", id, w.Code, w.Body)
		}
		if p, err := provider.Find(id); err != nil || !p.RestsOnlySpent() {
			t.Errorf("%s: a Save lost it: %+v %v", id, p, err)
		}
	}
}
