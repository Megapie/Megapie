package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func TestCanceledRouteUsageKeepsAttemptedModel(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "fallback"
		if grouped {
			name = "group"
		}
		t.Run(name, func(t *testing.T) {
			fresh(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, `{"error":{"message":"rate limited"}}`)
			}))
			defer first.Close()
			sent := make(chan string, 1)
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model string `json:"model"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				sent <- body.Model
				cancel()
				<-r.Context().Done()
			}))
			defer second.Close()
			primary := provider.Provider{ID: "primary", Name: "Primary", Key: "test", Chat: first.URL + "/v1", Models: []string{"first"}}
			if grouped {
				primary.Models = []string{"Second"}
			} else {
				primary.Fallback = []string{"spare/second"}
			}
			for _, p := range []provider.Provider{primary, {ID: "spare", Name: "Spare", Key: "test", Chat: second.URL + "/v1", Models: []string{"second"}}} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			requested := "primary/first"
			if grouped {
				orderedTestGroup(t, "second", "primary/Second", "spare/second")
				requested = provider.GroupPrefix + provider.AutoGroupID("second")
			}
			s := New()
			body := `{"model":"` + requested + `","messages":[{"role":"user","content":"hi"}]}`
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx))
			if w.Code != 429 || w.Body.String() != `{"error":{"message":"rate limited"}}` || len(lastRoute(s).Tries) != 1 || len(sent) != 0 {
				t.Fatalf("rate limit: %d %s", w.Code, w.Body)
			}
			if grouped {
				orderedTestGroup(t, "second", "spare/second", "primary/Second")
			} else {
				requested = "spare/second"
			}
			body = `{"model":"` + requested + `","messages":[{"role":"user","content":"hi again"}]}`
			s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx))
			select {
			case model := <-sent:
				if model != "second" {
					t.Fatalf("upstream was sent model %q", model)
				}
			default:
				t.Fatal("the second client request did not reach the selected provider")
			}
			records, handedOn := answersOf(usage.Load(time.Time{}))
			if len(records) != 2 || len(handedOn) != 0 || records[0].Provider != "primary" || records[0].Status != 429 || !strings.Contains(records[0].Error, "rate limited") || records[1].RouteID == records[0].RouteID {
				t.Fatalf("independent requests: %+v, handed on %+v", records, handedOn)
			}
			r := records[1]
			if r.Provider != "spare" || r.Model != "second" || r.Requested != requested || r.Status != 499 || r.Served != "" || r.Input+r.Output != 0 {
				t.Fatalf("canceled ledger entry: %+v", r)
			}
		})
	}
}

func TestCanceledGroupQuotaUsageStaysOnTheSecondAccount(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := quotaAccounts(t, func(acct string, n int) reply {
		if acct == "1" {
			return reply{429, "application/json", backendOut}
		}
		cancel()
		return reply{503, "application/json", backend500}
	})
	const model = "auto/gpt-5.5"
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(codexKindBody(model, "t", "t"))).WithContext(ctx)
	req.Header = codexKindHeaders("", "t")
	s := New()
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)
	answers, handed := answersOf(usage.Load(time.Time{}))
	if got := b.got(); got != "1 2" || len(answers) != 1 || len(handed) != 1 || handed[0].Account() != "me@example.com" || handed[0].Status != 429 || !strings.Contains(handed[0].Error, "usage limit") || answers[0].Account() != "b@example.com" || answers[0].Model != "gpt-5.5" || answers[0].Requested != provider.GroupPrefix+provider.AutoGroupID("gpt-5.5") || answers[0].Status != 499 || answers[0].Input+answers[0].Output != 0 || answers[0].RouteID != handed[0].RouteID {
		t.Fatalf("accounts %q, handed %+v, canceled %+v", got, handed, answers)
	}
}
