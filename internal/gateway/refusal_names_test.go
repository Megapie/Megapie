package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

func TestRefusalAccountVisibility(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	keys, secrets := newCaller(t, "Owner", "Budget", "Models", "Assigned", "Quotas")
	first, second := provider.KeyID(firstKey), provider.KeyID(secondKey)
	up := newVendorAPI(t)
	const private = "private@example.test"
	const named = "named desk"
	saveVendor(t, provider.Provider{ID: "fake", Name: "Fake", Chat: up.URL + "/v1", Models: []string{"m1", "embed-1"},
		Key: firstKey, KeyName: named, Keys: []provider.KeyAccount{{Key: secondKey, Name: private}},
		AccountCaps: map[string]int{first: 80, second: 90}})
	until := time.Now().Add(time.Hour)
	keyWindows(t, map[string]provider.Allowance{firstKey: week(98, until), secondKey: week(99, until)})
	for op, change := range map[string]access.Change{
		"limit-key":    {Key: keys[1].ID, Limit: &access.Limit{Period: "day", Tokens: 1_000_000}},
		"models-key":   {Key: keys[2].ID, Models: []string{"fake/m1", "fake/embed-1"}},
		"accounts-key": {Key: keys[3].ID, Accounts: []string{"fake/" + first}},
		"quotas-key":   {Key: keys[4].ID, Quotas: true},
	} {
		if _, err := access.Update(op, change); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := access.Update("models-key", access.Change{Key: keys[4].ID, Models: []string{"fake/*"}}); err != nil {
		t.Fatal(err)
	}
	s, ws := sockServer(t)
	h := lanGuard(s.Handler())
	const local = "127.0.0.1:52144"
	const remote = "192.168.1.42:50211"
	const chat = `{"model":"fake/m1","messages":[{"role":"user","content":"hello"}],"max_tokens":16}`
	for _, tc := range []struct {
		name, addr, token     string
		wantFirst, wantSecond bool
	}{
		{"local", local, "", true, true},
		{"owner", remote, secrets[0], true, true},
		{"budget", remote, secrets[1], false, false},
		{"models here", local, secrets[2], false, false},
		{"assigned", remote, secrets[3], true, false},
		{"quotas", remote, secrets[4], true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, path := range []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1/embeddings"} {
				body := chat
				if path == "/v1/embeddings" {
					body = `{"model":"fake/embed-1","input":"hello"}`
				} else if path == "/v1/responses" {
					body = `{"model":"fake/m1","input":"hello"}`
				}
				w := nativeDo(h, "POST", path, tc.addr, body, "Content-Type", "application/json", "Authorization", "Bearer "+tc.token)
				got := w.Body.String()
				if w.Code != 429 || !json.Valid(w.Body.Bytes()) || !strings.Contains(got, "cap") || !strings.Contains(got, "Fake") || w.Header().Get("Retry-After") == "" {
					t.Errorf("%s: %d %s %s", path, w.Code, w.Header().Get("Retry-After"), got)
				}
				if strings.Contains(got, named) != tc.wantFirst || strings.Contains(got, private) != tc.wantSecond {
					t.Errorf("%s: %s", path, got)
				}
			}
		})
	}
	for _, actor := range []struct {
		name, secret, vendorKey string
		names                   bool
	}{{"routed owner", secrets[0], firstKey, true}, {"remote selection", secrets[2], firstKey, false}, {"second selection", secrets[2], secondKey, false}} {
		t.Run(actor.name, func(t *testing.T) {
			keyWindows(t, map[string]provider.Allowance{actor.vendorKey: week(99, until)})
			w := nativeDo(h, "POST", "/v1/chat/completions", remote, chat, "Authorization", "Bearer "+actor.secret, provider.RemoteHeldHeader, "fake/"+provider.KeyID(actor.vendorKey))
			if w.Code != 429 || w.Header().Get(provider.RemoteHoldsHeader) != "1" || strings.Contains(w.Body.String(), named) != actor.names || strings.Contains(w.Body.String(), private) {
				t.Errorf("held %q: %d %s", w.Header().Get(provider.RemoteHoldsHeader), w.Code, w.Body)
			}
		})
	}
	var seenFirst, seenSecond bool
	for _, route := range s.Trace(t.Context(), 0, 0).Routes {
		if route.CallerKey != keys[2].ID || route.CapHeld == nil {
			continue
		}
		seenFirst = seenFirst || route.CapHeld.Who == named
		seenSecond = seenSecond || route.CapHeld.Who == private
	}
	if !seenFirst || !seenSecond {
		t.Errorf("owner trace lost the accounts behind a restricted key: %t %t", seenFirst, seenSecond)
	}
	client, _, err := dialSock(t, ws, "/v1/responses", http.Header{"Authorization": {"Bearer " + secrets[2]}})
	if err != nil {
		t.Fatal(err)
	}
	got := last(client.turn(create("", userHi))).Raw
	if !strings.Contains(got, "cap") || strings.Contains(got, named) || strings.Contains(got, private) {
		t.Errorf("socket: %s", got)
	}
	if n := len(up.asked()); n != 0 {
		t.Errorf("asked the capped provider %d times", n)
	}
}

func TestRefusalAtCapacityKeepsAccountPrivate(t *testing.T) {
	for _, limit := range []string{"requests at once", "conversations", "queued stream"} {
		t.Run(limit, func(t *testing.T) {
			fresh(t)
			keys, secrets := newCaller(t, "Models")
			if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"fake/m1", "fake/embed-1"}}); err != nil {
				t.Fatal(err)
			}
			busy, release := make(chan struct{}, 2), make(chan struct{})
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > 2 {
					http.Error(w, "unexpected request", 500)
					return
				}
				select {
				case busy <- struct{}{}:
				case <-r.Context().Done():
					return
				}
				select {
				case <-release:
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(chatOK))
				case <-r.Context().Done():
				}
			}))
			defer up.Close()
			p := provider.Provider{ID: "fake", Name: "Fake", Chat: up.URL + "/v1", Models: []string{"m1", "embed-1"}, Key: firstKey, KeyName: "desk-one", Keys: []provider.KeyAccount{{Key: secondKey, Name: "desk-two"}}}
			if limit == "conversations" {
				p.MaxSessions = 1
			} else {
				p.MaxConcurrency = new(1)
				p.NoQueue = limit != "queued stream"
				if !p.NoQueue {
					p.QueueWait = 1
					k, w := keepHeldAfter, watchEvery
					keepHeldAfter, watchEvery = 80*time.Millisecond, 10*time.Millisecond
					t.Cleanup(func() { keepHeldAfter, watchEvery = k, w })
				}
			}
			saveVendor(t, p)
			h := New().Handler()
			ask := func(session, secret string) *httptest.ResponseRecorder {
				return nativeDo(h, "POST", "/v1/chat/completions", "127.0.0.1:50119", `{"model":"fake/m1","messages":[{"role":"user","content":"`+session+`"}]}`, SessionHeader, session, "Authorization", "Bearer "+secret)
			}
			done := make(chan *httptest.ResponseRecorder, 2)
			defer func() {
				close(release)
				for range 2 {
					if w := <-done; w.Code != 200 {
						t.Errorf("active request: %d %s", w.Code, w.Body)
					}
				}
			}()
			for _, id := range []string{"one", "two"} {
				go func() { done <- ask(id, "") }()
			}
			for range 2 {
				select {
				case <-busy:
				case <-time.After(5 * time.Second):
					t.Fatal("two requests did not start")
				}
			}
			if limit == "queued stream" {
				w := nativeDo(h, "POST", "/v1/chat/completions", here, `{"model":"fake/m1","stream":true,"messages":[{"role":"user","content":"queued"}]}`, SessionHeader, "queued", "Authorization", "Bearer "+secrets[0])
				got := w.Body.String()
				if w.Code != 200 || !strings.Contains(got, ": keepalive") || !strings.Contains(got, `"error"`) || !strings.Contains(got, "requests at once") || strings.Contains(got, "desk-") {
					t.Errorf("stream: %d %s", w.Code, got)
				}
				return
			}
			for _, key := range []string{"", secrets[0]} {
				w := ask("another", key)
				got := w.Body.String()
				if w.Code != 429 || !strings.Contains(got, limit) || strings.Contains(got, "desk-") != (key == "") {
					t.Errorf("held %v: %d %s", key != "", w.Code, got)
				}
				if limit == "requests at once" {
					w = nativeDo(h, "POST", "/v1/embeddings", here, `{"model":"fake/embed-1","input":"hello"}`, "Authorization", "Bearer "+key)
					got = w.Body.String()
					if w.Code != 429 || w.Header().Get("Retry-After") != "1" || !strings.Contains(got, limit) || strings.Contains(got, "desk-") != (key == "") {
						t.Errorf("embeddings held %v: %d %s", key != "", w.Code, got)
					}
				}
			}
		})
	}
}
