package gateway

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestOfflineRestsNobody(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(map[bool]string{false: "custom", true: "remote"}[remote], func(t *testing.T) {
			fresh(t)
			var attempts, dials atomic.Int32
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				attempts.Add(1)
				panic(http.ErrAbortHandler)
			}))
			defer first.Close()
			spare := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Error("alternate provider got the request")
				io.WriteString(w, chatOK)
			}))
			spare.Config.ConnState = func(_ net.Conn, st http.ConnState) {
				if st == http.StateNew {
					dials.Add(1)
				}
			}
			spare.Start()
			defer spare.Close()
			for id, url := range map[string]string{"a": first.URL, "b": spare.URL} {
				p := provider.Provider{ID: id, Name: id, Key: "sk-magpie-" + id, Chat: url + "/v1", Models: []string{"m"}}
				if remote {
					p.Preset = provider.RemoteMagpiePreset
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			for i := 1; i <= 2; i++ {
				status, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
				if status != 502 || !strings.Contains(body, "EOF") || int(attempts.Load()) != i || dials.Load() != 0 {
					t.Fatalf("turn %d: %d %s after %d upstream calls and %d alternate connections", i, status, body, attempts.Load(), dials.Load())
				}
				r := lastRoute(s)
				if len(r.Tries) != 1 || r.Tries[0].Rest != nil {
					t.Fatalf("tries: %+v", r.Tries)
				}
				checkNoAccountPenalty(t, "a", "a/m", "b", "b/m")
			}
		})
	}
}
