package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func imageSizeGroup(t *testing.T) {
	t.Helper()
	for _, ref := range []string{"a/m", "b/m"} {
		if err := provider.SetModelImage(ref, new(true)); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "a/m", "b/m")
}

func TestGroupReturnsImageSizeRefusal(t *testing.T) {
	for _, status := range []int{400, 413} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			fresh(t)
			const imagePrefix = "data:image/png;base64,"
			image := func(size int) string { return imagePrefix + strings.Repeat("A", size) }
			request := func(src string) string {
				return `{"model":"auto/m","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"` + src + `"}}]}]}`
			}
			a := &scripted{replies: []reply{
				{200, "", `{"choices":[{"message":{"role":"assistant","content":"from-a"},"finish_reason":"stop"}]}`},
				{status, "", `{"error":{"message":"model \"m\" rejects images larger than 1048576 bytes (got 1400000 bytes)"}}`},
				{200, "", `{"choices":[{"message":{"role":"assistant","content":"from-a"},"finish_reason":"stop"}]}`},
			}}
			b := &scripted{replies: []reply{{200, "", `{"choices":[{"message":{"role":"assistant","content":"from-b"},"finish_reason":"stop"}]}`}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			imageSizeGroup(t)
			s := New()
			if code, body := postAs(t, s, "", request(image(8))); code != 200 || !strings.Contains(body, "from-a") || a.n != 1 || b.n != 0 {
				t.Fatalf("small image: %d %s (a %d, b %d)", code, body, a.n, b.n)
			}
			if code, body := postAs(t, s, "", request(image(1<<20))); code != status || !strings.Contains(body, "rejects images larger than 1048576 bytes (got 1400000 bytes)") || a.n != 2 || b.n != 0 {
				t.Fatalf("large image refusal: %d %s (a %d, b %d)", code, body, a.n, b.n)
			}
			tries := lastRoute(s).Tries
			if len(tries) != 1 || tries[0].Status != status || tries[0].Rest != nil {
				t.Fatalf("image-size limitation did not fail over without a cooldown: %+v", tries)
			}
			if code, body := postAs(t, s, "", request(image(8))); code != 200 || !strings.Contains(body, "from-a") || a.n != 3 || b.n != 0 {
				t.Fatalf("member did not serve a later small image: %d %s (a %d, b %d)", code, body, a.n, b.n)
			}
		})
	}
}

func TestGroupReturnsImageCountRefusal(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var keys []string
	const freepi400 = `{"error":{"message":"FreePi: send images inline as PNG, JPEG, GIF or WebP (at most 16 new images and 64 in total per request)"}}`
	var callN int
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		callN++
		n := callN
		keys = append(keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, freepi400)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"from-a"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(a.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "FreePi", Key: "k1", Keys: []provider.KeyAccount{{Name: "Second", Key: "k2"}},
		Chat: a.URL + "/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	b := &scripted{replies: []reply{{200, "", `{"choices":[{"message":{"role":"assistant","content":"from-b"},"finish_reason":"stop"}]}`}}}
	scriptedOn(t, "b", provider.Chat, b)
	imageSizeGroup(t)
	s := New()
	req := `{"model":"auto/m","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`
	if code, body := postAs(t, s, "", req); code != 400 || body != freepi400 || b.n != 0 {
		t.Fatalf("unexpected image count refusal: %d %s (b %d)", code, body, b.n)
	}
	tries := lastRoute(s).Tries
	if len(tries) != 1 || tries[0].Status != 400 || tries[0].Rest != nil {
		t.Fatalf("image-count refusal did not fail over without cooldown: %+v", tries)
	}
	mu.Lock()
	gotKeys := append([]string(nil), keys...)
	mu.Unlock()
	if len(gotKeys) != 1 {
		t.Fatalf("provider a sibling key was also tried: %v", gotKeys)
	}
	// A subsequent request with fewer images still hits member a immediately.
	if code, body := postAs(t, s, "", req); code != 200 || !strings.Contains(body, "from-a") || b.n != 0 {
		t.Fatalf("member a was cooled after image-count refusal: %d %s (b %d)", code, body, b.n)
	}
}

func TestImageSizeRefusalSkipsTheProvidersOtherKeys(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var keys []string
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		keys = append(keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"model \"m\" rejects images larger than 1048576 bytes (got 1400000 bytes)"}}`)
	}))
	t.Cleanup(a.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k1", Keys: []provider.KeyAccount{{Name: "Second", Key: "k2"}},
		Chat: a.URL + "/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	b := &scripted{replies: []reply{{200, "", `{"choices":[{"message":{"role":"assistant","content":"from-b"},"finish_reason":"stop"}]}`}}}
	scriptedOn(t, "b", provider.Chat, b)
	imageSizeGroup(t)
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,`+strings.Repeat("A", 1<<20)+`"}}]}]}`)
	mu.Lock()
	defer mu.Unlock()
	if code != 400 || !strings.Contains(body, "rejects images larger than 1048576 bytes (got 1400000 bytes)") || len(keys) != 1 || b.n != 0 {
		t.Fatalf("%d %s (a's keys %v, b %d): the image went to the provider's other key", code, body, keys, b.n)
	}
}
