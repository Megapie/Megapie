package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

func TestSideMinuteCountsOnlyRequestsSent(t *testing.T) {
	for _, tt := range []struct{ path, op, model, body string }{
		{"/v1/embeddings", "embeddings", "embed-1", `{"model":"auto/embed-1","input":"hi"}`},
		{"/v1/systemone", "", "jev-latest", `{"model":"auto/jev-latest","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`},
	} {
		t.Run(tt.path, func(t *testing.T) {
			fresh(t)
			var sent []string
			var mu sync.Mutex
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				sent = append(sent, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"data":[],"answers":{},"usage":{"input_tokens":5}}`))
			}))
			defer up.Close()
			for _, id := range []string{"left", "right"} {
				p := provider.Provider{ID: id, Name: id, Key: "key-" + id, MaxRPM: 1, QueueWait: 1}
				if tt.op == "embeddings" {
					p.Chat, p.Models = up.URL+"/v1", []string{tt.model}
				} else {
					p.Decide = up.URL + "/v1"
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			orderedTestGroup(t, tt.model, "left/"+tt.model, "right/"+tt.model)
			s := New()
			h := s.Handler()
			for i, want := range []string{"left", "right", ""} {
				rec := keysCall(h, "POST", tt.path, fromHere, "", tt.body)
				tr := lastRoute(s)
				if want != "" {
					if rec.Code != 200 || tr.Provider != want || len(tr.Tries) != 1 || tr.Tries[0].ID != want || !tr.Tries[0].Done {
						t.Errorf("request %d: %d %s, route %s, tries %+v; want one send to %s", i+1, rec.Code, rec.Body, tr.Provider, tr.Tries, want)
					}
				} else if after, _ := strconv.Atoi(rec.Header().Get("Retry-After")); rec.Code != 429 || after <= 1 || !tr.Done || tr.Status != 429 || len(tr.Tries) != 0 || len(tr.Usage) != 0 {
					t.Errorf("both minutes full: %d %s, retry after %d, status %d, tries %d, usage %v", rec.Code, rec.Body, after, tr.Status, len(tr.Tries), tr.Usage)
				}
				rows := usageRows(t, tt.op, i+1)
				if len(rows) != i+1 {
					t.Fatalf("request %d has %d total usage rows", i+1, len(rows))
				}
				row := rows[i]
				if row.RouteID != tr.ID || row.Status != tr.Status || row.Requested != "auto/"+tt.model || row.RetriedRequest() || row.Rejected != (want == "") {
					t.Errorf("request %d recorded as %+v", i+1, row)
				}
				if want == "" && (row.ProviderKeyID != "" || row.Input != 0) || want != "" && (row.Provider != want || row.ProviderKeyID != provider.KeyID("key-"+want) || row.Input != 5) {
					t.Errorf("request %d: billed %s/%s for %d tokens", i+1, row.Provider, row.ProviderKeyID, row.Input)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(sent, []string{"Bearer key-left", "Bearer key-right"}) {
				t.Fatalf("upstream received %v", sent)
			}
		})
	}
}

const oneJudgment = `{"model":"judge/jev-latest","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`

func TestSystemOneTransportFailureHasUsage(t *testing.T) {
	for _, stage := range []string{"headers", "body", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			fresh(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage == "headers" {
					panic(http.ErrAbortHandler)
				}
				w.Header().Set("Content-Length", "120")
				w.Write([]byte(`{"usage":{"input_tokens":25}}`))
				w.(http.Flusher).Flush()
				if stage == "cancel" {
					cancel()
					<-r.Context().Done()
				}
			}))
			defer up.Close()
			if err := provider.Save(provider.Provider{ID: "judge", Name: "Judge", Decide: up.URL + "/v1", Key: "judge-key"}); err != nil {
				t.Fatal(err)
			}
			s := New()
			req := httptest.NewRequestWithContext(ctx, "POST", "/v1/systemone", strings.NewReader(oneJudgment))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			want := http.StatusBadGateway
			if stage == "cancel" {
				want = usage.StatusCanceled
			}
			tr, row := oneSideRoute(t, s, "")
			if rec.Code != want || tr.Status != want || len(tr.Tries) != 1 || tr.Tries[0].Status != want || row.Status != want || row.Rejected || row.Input != 0 || row.Error == "" || row.ProviderKeyID != provider.KeyID("judge-key") {
				t.Fatalf("response %d %s, tries %+v, row %+v", rec.Code, rec.Body, tr.Tries, row)
			}
			if stage == "cancel" && (tr.Tries[0].Fail != failCanceled || tr.Tries[0].Rest != nil) {
				t.Fatalf("canceled try %+v", tr.Tries[0])
			}
		})
	}
}

func TestRetrievalCanceledWhileWaiting(t *testing.T) {
	for _, want := range []int{usage.StatusCanceled, http.StatusGatewayTimeout} {
		t.Run(strconv.Itoa(want), func(t *testing.T) {

			s, l := shelved(t)
			p, err := provider.Find("lib")
			if err != nil {
				t.Fatal(err)
			}
			p.MaxConcurrency = new(1)
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			h := s.Handler()
			who := "lib#" + provider.KeyID("key")
			rel, _, err := s.lanes.take(t.Context(), who, 1, 0, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer rel.discard()
			const body = `{"model":"lib/embed-1","input":"hi"}`
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, "POST", "/v1/embeddings", strings.NewReader(body))
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { defer close(done); h.ServeHTTP(rec, req) }()
			waitFor(t, "waiting for the provider's slot", func() bool {
				select {
				case <-done:
					t.Fatalf("returned before a slot opened: %d %s", rec.Code, rec.Body)
				default:
				}
				return s.Lanes()[who].Waiting == 1
			})
			tr := lastRoute(s)
			if tr.Phase != phaseQueue || len(tr.Tries) != 0 {
				t.Errorf("waiting in %q with %d tries", tr.Phase, len(tr.Tries))
			}
			if want == usage.StatusCanceled {
				cancel()
			}
			<-done
			tr, row := oneSideRoute(t, s, "embeddings")
			if rec.Code != want || tr.Status != want || tr.Canceled != (want == usage.StatusCanceled) || len(tr.Tries) != 0 || !row.Rejected || row.ProviderKeyID != "" || s.Lanes()[who].Waiting != 0 || len(l.got("/v1/embeddings")) != 0 {
				t.Fatalf("canceled: %d tries, %d waiting, row %+v", len(tr.Tries), s.Lanes()[who].Waiting, row)
			}
			rel.discard()
			if code, raw := postRetrieval(t, s, "/v1/embeddings", body); code != 200 || len(l.got("/v1/embeddings")) != 1 {
				t.Fatalf("after cancellation: %d %s", code, raw)
			}
		})
	}
}

func TestSideRequestsShareTheProviderLane(t *testing.T) {
	for _, tc := range sideCalls() {
		if !tc.routed {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			var sent atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !asksTheVendor(r) {
					listsVideo(w, r)
					return
				}
				sent.Add(1)
				w.WriteHeader(503)
			}))
			defer up.Close()
			r := tc.ask(t, up.URL)
			p, err := provider.Find("v")
			if err != nil {
				t.Fatal(err)
			}
			p.MaxConcurrency, p.NoQueue = new(1), true
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			s := New()
			release, ok := s.lanes.acquire(t.Context(), "v#"+provider.KeyID(p.Key), 1)
			if !ok {
				t.Fatal("could not occupy the lane")
			}
			defer release()
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != 429 || w.Header().Get("Retry-After") != "1" || sent.Load() != 0 {
				t.Fatalf("full lane: %d %s, %d sent", w.Code, w.Body, sent.Load())
			}
			tr := lastRoute(s)
			if !tr.Done || tr.Status != 429 || len(tr.Tries) != 0 || tr.Phase != "" {
				t.Fatalf("full lane: %d, %d tries, phase %q", tr.Status, len(tr.Tries), tr.Phase)
			}
			var rows []usage.Record
			waitFor(t, "rejected request", func() bool { rows = usage.Load(time.Time{}); return len(rows) > 0 })
			if len(rows) != 1 || rows[0].RouteID != tr.ID || !rows[0].Rejected || rows[0].ProviderKeyID != "" || rows[0].Status != 429 || rows[0].OwnCost != nil {
				t.Fatalf("full lane recorded as %+v", rows)
			}
		})
	}
}

func TestSystemOneKeepsTheLastUpstreamAnswer(t *testing.T) {
	fresh(t)
	f := &decideFleet{status: map[string]int{"first": 503}}
	up := f.serve()
	defer up.Close()
	for _, key := range []string{"first", "second"} {
		if err := provider.Save(provider.Provider{ID: key, Name: key, Decide: up.URL + "/v1", Key: key, MaxRPM: 1, QueueWait: 1}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "jev-latest", "first/jev-latest", "second/jev-latest")
	s := New()
	ask := func(model string) *httptest.ResponseRecorder {
		return keysCall(s.Handler(), "POST", "/v1/systemone", fromHere, "", strings.Replace(oneJudgment, "judge/jev-latest", model, 1))
	}
	if rec := ask("second/jev-latest"); rec.Code != 200 {
		t.Fatalf("prime: %d %s", rec.Code, rec.Body)
	}
	rec := ask("auto/jev-latest")
	tr := lastRoute(s)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "no capacity for •••••") || strings.Contains(rec.Body.String(), "first") || tr.Provider != "first" || tr.Status != 503 || len(tr.Tries) != 1 || !tr.Done {
		t.Fatalf("got %d %s, route %s %d with %d tries", rec.Code, rec.Body, tr.Provider, tr.Status, len(tr.Tries))
	}
	if sent := f.took(); !slices.Equal(sent, []string{"second", "first"}) {
		t.Fatalf("sent to %v", sent)
	}
	rows := usageRows(t, "", 2)
	if len(rows) != 2 || rows[1].RouteID != tr.ID || rows[1].Status != 503 || rows[1].Provider != "first" || rows[1].RetriedRequest() || rows[1].Rejected {
		t.Fatalf("ledger %+v", rows)
	}
}

func TestSystemOneSpendCap(t *testing.T) {
	fresh(t)
	f := &decideFleet{status: map[string]int{}}
	up := f.serve()
	defer up.Close()
	if err := provider.Save(provider.Provider{ID: "judge", Name: "Judge", Decide: up.URL + "/v1", Key: "judge-key"}); err != nil {
		t.Fatal(err)
	}
	model := "judge/jev-latest"
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Decide: up.URL + "/v1", Key: "other-key"}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "jev-latest", model)
	st := settings.Load()
	st.ModelPrices = map[string]settings.ModelPrice{model: {Input: new(1.0), Output: new(1.0), CacheRead: new(0.0), CacheWrite: new(0.0)}}
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetKeySpendCap("judge", provider.KeyID("judge-key"), &provider.SpendCap{USD: 1, Period: provider.SpendDay}); err != nil {
		t.Fatal(err)
	}
	usage.Append(usage.Record{Time: time.Now(), Agent: "codex", Provider: "judge", Model: "jev-latest", ProviderKeyID: provider.KeyID("judge-key"), Input: 2e6, Status: 200})
	s := New()
	for _, target := range []string{model, "auto/jev-latest"} {
		rec := keysCall(s.Handler(), "POST", "/v1/systemone", fromHere, "", strings.ReplaceAll(oneJudgment, model, target))
		if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "spend cap") {
			t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
	if sent := f.took(); len(sent) > 0 {
		t.Errorf("sent to %v", sent)
	}
	rows := usageRows(t, "", 3)
	if len(rows) != 3 || !rows[1].Rejected || !rows[2].Rejected || rows[1].ProviderKeyID != "" || rows[2].ProviderKeyID != "" {
		t.Fatalf("want the initial spend and two local rejections, got %d rows", len(rows))
	}
}

func TestSideRefusalBeforeSendingReturnsTheMinute(t *testing.T) {
	_, other := decidingProviders(t)
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	p.MaxRPM, p.QueueWait = 1, 1
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	s := New()
	code, raw := postJSON(t, s, "/v1/decisions", decisionAsked("relay/gpt-6-luna"))
	if code != 400 || len(other.all()) != 0 {
		t.Fatalf("local refusal: %d %s", code, raw)
	}
	tr, row := oneSideRoute(t, s, "decisions")
	if tr.Status != 400 || len(tr.Tries) != 0 || !row.Rejected || row.ProviderKeyID != "" {
		t.Errorf("local refusal: %d tries, row %+v", len(tr.Tries), row)
	}
	if used := s.rpms.used("relay#" + provider.KeyID(p.Key)); used != 0 {
		t.Fatalf("unsent request used %d of the minute", used)
	}
}

func TestImageWaitsOnTheSelectedGroupMember(t *testing.T) {
	for _, wait := range []bool{false, true} {
		t.Run("wait="+strconv.FormatBool(wait), func(t *testing.T) {
			s, first := easeled(t)
			other := &easel{}
			up := httptest.NewServer(other)
			defer up.Close()
			art := mustFind(t, "art")
			art.MaxConcurrency = new(1)
			second := provider.Provider{ID: "second", Name: "Second", Chat: up.URL + "/v1", Key: "key", Models: []string{"gpt-image-1"}, MaxConcurrency: new(1)}
			for _, p := range []provider.Provider{art, second} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			orderedTestGroup(t, "gpt-image-1", "art/gpt-image-1", "second/gpt-image-1")
			occupy := func(p provider.Provider) func() {
				t.Helper()
				release, ok := s.lanes.acquire(t.Context(), meterWho(p), 1)
				if !ok {
					t.Fatalf("could not occupy %s", p.ID)
				}
				return sync.OnceFunc(release)
			}
			free := occupy(art)
			defer free()
			if wait {
				defer occupy(second)()
			}
			const path = "/v1/images/generations"
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(`{"model":"auto/gpt-image-1","prompt":"a MegaPie"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { defer close(done); s.Handler().ServeHTTP(rec, req) }()
			want := "second"
			if wait {
				want = "art"
				waitFor(t, "member waiting", func() bool {
					select {
					case <-done:
						t.Fatalf("returned before the member opened: %d %s", rec.Code, rec.Body)
					default:
					}
					return s.Lanes()[meterWho(art)].Waiting == 1
				})
				free()
			}
			<-done
			tr, row := oneSideRoute(t, s, "generate_content")
			if rec.Code != 200 || len(first.got(path))+len(other.got(path)) != 1 || (len(first.got(path)) == 1) != wait || len(tr.Tries) != 1 || tr.Provider != want || row.Provider != want || row.RetriedRequest() {
				t.Fatalf("want one draw on %s, got %d %s, route %s (%d tries), billed %s", want, rec.Code, rec.Body, tr.Provider, len(tr.Tries), row.Provider)
			}
		})
	}
}
