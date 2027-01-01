package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// usageRows waits for n usage rows of op, and answers those there are.
func usageRows(t *testing.T, op string, n int) []usage.Record {
	t.Helper()
	var got []usage.Record
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got = got[:0]
		for _, r := range usage.Load(time.Time{}) {
			if r.Operation == op {
				got = append(got, r)
			}
		}
		if len(got) >= n {
			break
		}
	}
	return got
}

// oneSideRoute is the one route s has, done, which the one usage row of op
// names: what Routing lists of a request Usage lists.
func oneSideRoute(t *testing.T, s *Server, op string) (Route, usage.Record) {
	t.Helper()
	rows := usageRows(t, op, 1)
	if len(rows) != 1 {
		t.Fatalf("%d usage rows of %s, want 1: %+v", len(rows), op, rows)
	}
	routes := s.Trace(context.Background(), 0, 0).Routes
	if len(routes) != 1 {
		t.Fatalf("Routing lists %d routes, want the request's one: %+v", len(routes), routes)
	}
	tr := routes[0]
	if !tr.Done || tr.ID == 0 || tr.ID != rows[0].RouteID {
		t.Fatalf("route %d (done %v) isn't the one the usage row names (%d)", tr.ID, tr.Done, rows[0].RouteID)
	}
	if tr.Kind != "" {
		t.Fatalf("route kind %q: the page would call it an unrecognized purpose", tr.Kind)
	}
	if tr.Agent == "" || tr.Agent != rows[0].Agent || tr.Session != rows[0].Session || tr.Status != rows[0].Status {
		t.Fatalf("route %+v doesn't say what its usage row does: %+v", tr, rows[0])
	}
	// each try has its seat in the order, as the page finds it
	for _, try := range tr.Tries {
		found := false
		for _, w := range tr.Order {
			found = found || w.ID == try.ID && w.Model == try.Model
		}
		if !found || !try.Done {
			t.Fatalf("try %+v (seated %v) in order %+v", try, found, tr.Order)
		}
	}
	return tr, rows[0]
}

// zzzkl3994 on Discord: a video the magpie-image MCP made was in Usage's
// requests and not on Routing's. Every request magpie sends is listed on
// Routing: an image, a video's start (once, however often it is polled
// and fetched) and an embedding, as a chat is, with its one usage row.
func TestImageIsOnRouting(t *testing.T) {
	s, _ := easeled(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"art/gpt-image-1","prompt":"a MegaPie"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "claude-code/2.1.0 "+DrawAgent)
	req.Header.Set("X-Magpie-Session", "draw-session")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	tr, row := oneSideRoute(t, s, "generate_content")
	if tr.Provider != "art" || tr.Model != "art/gpt-image-1" || tr.Status != 200 || tr.Session != "draw-session" || tr.Error != "" {
		t.Fatalf("route %+v", tr)
	}
	if len(tr.Tries) != 1 || tr.Tries[0].ID != "art" || tr.Tries[0].Model != "gpt-image-1" || tr.Tries[0].Status != 200 {
		t.Fatalf("tries %+v", tr.Tries)
	}
	if tr.Tokens != row.Input+row.Output || len(tr.Usage) == 0 {
		t.Fatalf("route tokens %d usage %+v, row %+v", tr.Tokens, tr.Usage, row)
	}
}

func TestFailedImageIsOnRouting(t *testing.T) {
	newGrokMedia(t)
	s := New()
	code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"grok/grok-imagine-image","prompt":"REFUSED"}`)
	if code != 400 {
		t.Fatalf("%d %s", code, raw)
	}
	tr, _ := oneSideRoute(t, s, "generate_content")
	if tr.Provider != "grok" || tr.Status != 400 || !strings.Contains(tr.Error, "moderation") || len(tr.Tries) != 1 || tr.Tries[0].ID != "grok" || tr.Tries[0].Status != 400 {
		t.Fatalf("route %+v", tr)
	}
}

func TestVideoIsOnRoutingOnce(t *testing.T) {
	newGrokMedia(t)
	s := New()
	id := startTestVideo(t, s, "a kite sways")
	for range 3 {
		if code, _, raw, _ := request(t, s, "GET", "/v1/videos/"+id, "", ""); code != 200 {
			t.Fatalf("poll %d %s", code, raw)
		}
	}
	if code, _, raw, _ := request(t, s, "GET", "/v1/videos/"+id+"/content", "", ""); code != 200 {
		t.Fatalf("content %d %s", code, raw)
	}
	tr, _ := oneSideRoute(t, s, "generate_content")
	if tr.Provider != "grok" || tr.Model != "grok/grok-imagine-video" || tr.Status != 200 || len(tr.Tries) != 1 || tr.Tries[0].ID != "grok" || tr.Tries[0].Model != "grok-imagine-video" {
		t.Fatalf("route %+v", tr)
	}
}

func TestRefusedVideoIsOnRouting(t *testing.T) {
	newGrokMedia(t)
	s := New()
	code, _, raw, _ := request(t, s, "POST", "/v1/videos", "application/json", `{"model":"grok/grok-imagine-video","prompt":"TOOLONG"}`)
	if code != 400 {
		t.Fatalf("%d %s", code, raw)
	}
	tr, _ := oneSideRoute(t, s, "generate_content")
	if tr.Status != 400 || !strings.Contains(tr.Error, "Duration") || len(tr.Tries) != 1 || tr.Tries[0].Status != 400 {
		t.Fatalf("route %+v", tr)
	}
}

func TestEmbeddingAndRerankAreOnRouting(t *testing.T) {
	for _, tc := range []struct{ path, op, body, model string }{
		{"/v1/embeddings", "embeddings", `{"model":"lib/embed-1","input":["hello"]}`, "embed-1"},
		{"/v1/rerank", "rerank", `{"model":"lib/rerank-1","query":"q","documents":["a","b"]}`, "rerank-1"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			s, _ := shelved(t)
			if code, raw := postRetrieval(t, s, tc.path, tc.body); code != 200 {
				t.Fatalf("%d %s", code, raw)
			}
			tr, row := oneSideRoute(t, s, tc.op)
			var asked struct{ Model string }
			json.Unmarshal([]byte(tc.body), &asked)
			if tr.Provider != "lib" || tr.Model != asked.Model || tr.Status != 200 || len(tr.Tries) != 1 || tr.Tries[0].ID != "lib" || tr.Tries[0].Model != tc.model {
				t.Fatalf("route %+v", tr)
			}
			if tr.Tokens == 0 || tr.Tokens != row.Input+row.Output {
				t.Fatalf("route tokens %d, row %+v", tr.Tokens, row)
			}
			if row.ProviderKeyID == "" || len(tr.Usage) != 1 || tr.Usage[0].PricingRecord(time.Time{}).ProviderKeyID != row.ProviderKeyID {
				t.Fatalf("route usage lost the ledger's billed key: %+v, row %+v", tr.Usage, row)
			}
		})
	}
}

const echoedMediaKey = "sk-synthetic-media-secret"

func checkMediaRequests(t *testing.T, s *Server, op, first, last, key string) {
	t.Helper()
	rows := usageRows(t, op, 2)
	routes := s.Trace(context.Background(), 0, 0).Routes
	if len(rows) != 2 || len(routes) != 2 {
		t.Fatalf("two explicit requests: routes %+v usage %+v", routes, rows)
	}
	for i, row := range rows {
		name, k, status := first, echoedMediaKey, 502
		if i == 1 {
			name, k, status = last, key, 200
		}
		var tr Route
		for _, r := range routes {
			if r.ID == row.RouteID {
				tr = r
			}
		}
		if tr.ID == 0 || !tr.Done || tr.Status != status || len(tr.Tries) != 1 || tr.Tries[0].Status != status || tr.Tries[0].ID != name || tr.Tries[0].Rest != nil {
			t.Fatalf("route %d: %+v", i, tr)
		}

		if row.Provider != name || row.ProviderKeyID != provider.KeyID(k) || row.Requested != tr.Model {
			t.Errorf("usage shows %s with key %q for %s, want %s with its own key for %s", row.Provider, row.ProviderKeyID, row.Requested, name, tr.Model)
		}
		if row.Tries != 0 || row.HandedOn || row.RetriedRequest() {
			t.Errorf("unexpected retry count %d for %d routed attempt", row.Tries, len(tr.Tries))
		}
		call, ok := s.RouteCall(row.RouteID)
		if !ok || call.Model != tr.Model || call.Provider != row.Provider || call.Status != row.Status {
			t.Errorf("route %d cannot open its completed call on %s", tr.ID, name)
		}
		if call.Fallback != "" || strings.Contains(call.Error, echoedMediaKey) || strings.Contains(tr.Tries[0].Error, echoedMediaKey) || strings.Contains(row.Error, echoedMediaKey) {
			t.Error("a failed attempt exposed the provider key in request history")
		}
	}
	_, totals, _ := usage.Ledger(usage.All, usage.Filter{})
	if totals.Calls != 2 || totals.Retried != 0 || totals.Errors != 1 {
		t.Errorf("got %d calls (%d retried, %d failed), want one failure and an independent success", totals.Calls, totals.Retried, totals.Errors)
	}
}
