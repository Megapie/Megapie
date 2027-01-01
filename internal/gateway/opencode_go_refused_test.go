package gateway

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// What OpenCode Go answered AlanWu-lab on 2026-12-01 (plugins#1818), the
// messages as magpie's app.log has them, in the envelope Zen's 410 for a
// deprecated model has (zenDeprecated). The 400's envelope type and the
// URL the reporter's log elides ("...") are assumed: the log carries the
// message alone.
const (
	goHungergDeprecated = `{"type":"error","error":{"type":"ModelDeprecated","message":"Model hungerg-free has been deprecated. Use step-5 instead."}}`
	goHy4NotIncluded    = `{"type":"error","error":{"type":"ModelError","message":"Model hy4-flash-free isn't included in OpenCode Go. See the models it includes at ..."}}`
)

// goRefusing is an OpenCode Go key whose list, fetched before Go took
// hungerg-free and hy4-flash-free off, still names both, beside step-5,
// which Go lists now. models.dev is as it was before it marked
// hungerg-free deprecated and took hy4-flash-free off opencode-go, so the
// gateway's answer is all that tells.
// Go answers each model as it answered the reporter; zen says what
// Zen's free tier answers hy4-flash-free.
func goRefusing(t *testing.T, zen func() (*http.Response, error)) (*Server, func() []string) {
	t.Helper()
	fresh(t)
	old := allowances
	allowances = func(string) map[string]provider.Allowance { return nil }
	t.Cleanup(func() { allowances = old })
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	if err := os.WriteFile(catalog.CachePath(), []byte(`{"opencode-go":{"id":"opencode-go","models":{
		"glm-5.3":{"id":"glm-5.3","cost":{"input":1,"output":3.2,"cache_read":0.2}},
		"step-5":{"id":"step-5","cost":{"input":1,"output":2.7,"cache_read":0.1}},
		"hungerg-free":{"id":"hungerg-free","cost":{"input":0,"output":0,"cache_read":0}},
		"hy4-flash-free":{"id":"hy4-flash-free","cost":{"input":0,"output":0,"cache_read":0}}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	if err := catalog.SaveLive("go", provider.OpenCodeGoChat, []catalog.Model{{ID: "glm-5.3"}, {ID: "step-5"}, {ID: "hungerg-free"}, {ID: "hy4-flash-free"}}); err != nil {
		t.Fatal(err)
	}
	p := provider.Provider{ID: "go", Name: "OpenCode Go", Preset: "opencode-go", Catalog: "opencode-go", Key: "sk-go-users-own",
		Chat: provider.OpenCodeGoChat, Responses: provider.OpenCodeGoChat, Anthropic: provider.OpenCodeGoAnthropic}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reached []string
	s := New()
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		model := "?"
		for _, m := range []string{"glm-5.3", "step-5", "hungerg-free", "hy4-flash-free"} {
			if strings.Contains(string(b), `"model":"`+m+`"`) {
				model = m
			}
		}
		at := r.URL.Host + r.URL.Path
		goAsked := strings.HasPrefix(at, "opencode.ai/zen/go/") || strings.HasPrefix(at, "opencode.ai/inference/go/")
		mu.Lock()
		if goAsked {
			reached = append(reached, "go:"+model)
		} else {
			reached = append(reached, "zen:"+model)
		}
		mu.Unlock()
		if !goAsked {
			if !strings.HasPrefix(at, "opencode.ai/") || model != "hy4-flash-free" || zen == nil {
				t.Errorf("asked %s for %s", at, model)
				return nil, errors.New("not Go")
			}
			return zen()
		}
		if r.Header.Get("Authorization") != "Bearer sk-go-users-own" {
			t.Errorf("Go asked without the key: %v", r.Header)
		}
		js := http.Header{"Content-Type": {"application/json"}}
		switch model {
		case "hungerg-free":
			return &http.Response{StatusCode: http.StatusGone, Header: js, Body: io.NopCloser(strings.NewReader(goHungergDeprecated))}, nil
		case "hy4-flash-free":
			return &http.Response{StatusCode: http.StatusBadRequest, Header: js, Body: io.NopCloser(strings.NewReader(goHy4NotIncluded))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(streamFor(r.URL.Path, "from go")))}, nil
	})}
	return s, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), reached...) }
}

func TestOpenCodeGoRefusedModelsLeaveTheList(t *testing.T) {
	s, reached := goRefusing(t, func() (*http.Response, error) { return nil, errors.New("dial tcp: connection refused") })
	keyWindows(t, nil)
	t.Cleanup(func() {
		provider.Unretire("go", "hungerg-free")
		provider.Unretire("go", "hy4-flash-free")
	})
	if ids := listedModels(t, s); !slices.Contains(ids, "go/hungerg-free") || !slices.Contains(ids, "go/hy4-flash-free") {
		t.Fatalf("before: %v", ids)
	}

	rec := askGo(s, "hungerg-free")
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "Use step-5 instead.") {
		t.Fatalf("hungerg-free answered %d %s", rec.Code, rec.Body)
	}
	if rec.Body.String() != goHungergDeprecated {
		t.Errorf("changed 410: %s", rec.Body)
	}
	rec = askGo(s, "hy4-flash-free")
	if rec.Code != http.StatusBadRequest || rec.Body.String() != goHy4NotIncluded {
		t.Fatalf("hy4-flash-free answered %d %s", rec.Code, rec.Body)
	}
	for _, m := range []string{"hungerg-free", "hy4-flash-free"} {
		if !provider.Retired("go", m) {
			t.Errorf("%s still offered after explicit retirement or plan exclusion", m)
		}
	}
	ids := listedModels(t, s)
	if slices.Contains(ids, "go/hungerg-free") || slices.Contains(ids, "go/hy4-flash-free") {
		t.Errorf("retired or excluded model still visible: %v", ids)
	}
	if !slices.Contains(ids, "go/glm-5.3") || !slices.Contains(ids, "go/step-5") {
		t.Errorf("the provider's other models left with them: %v", ids)
	}
	checkNoAccountPenalty(t, "go", "go/hungerg-free", "go/hy4-flash-free")
	if rec := askGo(s, "glm-5.3"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "from go") {
		t.Fatalf("the key's other model wasn't served: %d %s", rec.Code, rec.Body)
	}
	if got := reached(); !slices.Equal(got, []string{"go:hungerg-free", "go:hy4-flash-free", "go:glm-5.3"}) {
		t.Fatalf("Go reached for %v", got)
	}
}

func TestOpenCodeGoNotIncludedFreeModelStaysOnGo(t *testing.T) {
	s, reached := goRefusing(t, func() (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(streamFor("/zen/v1/chat/completions", "from zen")))}, nil
	})
	keyWindows(t, nil)
	t.Cleanup(func() { provider.Unretire("go", "hy4-flash-free") })
	rec := askGo(s, "hy4-flash-free")
	if rec.Code != 400 || rec.Body.String() != goHy4NotIncluded {
		t.Fatalf("hy4-flash-free answered %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(reached(), " "); got != "go:hy4-flash-free" {
		t.Fatalf("asked %s", got)
	}
	if !provider.Retired("go", "hy4-flash-free") {
		t.Fatal("the catalog still offers a model the plan explicitly excludes")
	}
}
