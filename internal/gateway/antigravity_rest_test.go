package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// spentQuota is Google's 429 for a used-up plan that says nothing of when it
// is back.
const spentQuota = `{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`

// googleGroup is googleGroupFor on a model named m.
func googleGroup(t *testing.T, users []string, say func(w http.ResponseWriter, r *http.Request)) (*Server, *int) {
	return googleGroupFor(t, users, "m", say)
}

// googleAccounts signs users in to Gemini CLI, model listed.
func googleAccounts(t *testing.T, users []string, model string) {
	t.Helper()
	fresh(t)
	var logins []map[string]any
	for _, user := range users {
		logins = append(logins, map[string]any{
			"agent": "gemini", "user": user, "on": true,
			"auth": map[string]any{"access_token": user, "refresh_token": "ref-" + user, "project": "p1",
				"expiry_date": time.Now().Add(time.Hour).UnixMilli()},
		})
	}
	dir := filepath.Dir(provider.Path())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logins.json"), mustJSON(logins), 0o600); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch {
		case strings.Contains(r.URL.Path, ":loadCodeAssist"):
			body = `{"currentTier":{"id":"standard-tier"},"cloudaicompanionProject":"p1"}`
		case strings.Contains(r.URL.Path, ":retrieveUserQuota"):
			body = fmt.Sprintf(`{"buckets":[{"modelId":%q,"remainingFraction":1}]}`, model)
		case strings.Contains(r.URL.Path, ":listExperiments"):
			body = `{}`
		default:
			return nil, fmt.Errorf("unexpected request to %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	t.Cleanup(func() { http.DefaultClient = old })
	if err := catalog.SaveLive("gemini", "", []catalog.Model{{ID: model, Images: true}}); err != nil {
		t.Fatal(err)
	}
}

// googleGroupFor is a routing group whose first member holds the Gemini CLI
// accounts signed in at users, and whose second, "other", is another provider
// that answers anything. say is what those accounts' upstream answers. The
// second value counts how often an account's usage was asked of the vendor
// again.
func googleGroupFor(t *testing.T, users []string, model string, say func(w http.ResponseWriter, r *http.Request)) (*Server, *int) {
	t.Helper()
	googleAccounts(t, users, model)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m1","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"from the other"}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
	}))
	t.Cleanup(other.Close)
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k", Models: []string{model}, Anthropic: other.URL}); err != nil {
		t.Fatal(err)
	}
	order, on := provider.Ordered, true
	if err := provider.ConfigureGroup(provider.AutoGroupID(model), []string{"gemini/" + model, "other/" + model}, &order, &on); err != nil {
		t.Fatal(err)
	}
	askedUsage := new(int)
	oldAsk := staleAllowance
	staleAllowance = func(agent, user string) { *askedUsage++ }
	t.Cleanup(func() { staleAllowance = oldAsk })
	s := New()
	// the Google accounts' own upstream, which only the gateway asks;
	// any other member is answered by its own test server
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.Host, "googleapis.com") {
			return http.DefaultTransport.RoundTrip(r)
		}
		rec := httptest.NewRecorder()
		say(rec, r)
		return rec.Result(), nil
	})}
	return s, askedUsage
}

// claudeTurn is a turn as Claude Code sends it on the group, with system
// as the system instruction the client asked for.
func claudeTurn(model, system string) string {
	return `{"model":"auto/` + model + `","max_tokens":100,"system":` + quote(system) + `,"messages":[{"role":"user","content":"hi"}]}`
}

// turnOn posts a turn to this gateway and says what came back.
func turnOn(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

// A 429 that really is the plan used up — no such system prompt asking —
// still rests the account, as it did (#147, #530).
func TestAntigravityQuotaStillRests(t *testing.T) {
	s, askedUsage := googleGroup(t, []string{"u@example.com"}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, spentQuota)
	})
	code, out := turnOn(t, s, claudeTurn("m", "You are a helpful assistant."))
	if code != 200 || !strings.Contains(out, "from the other") {
		t.Fatalf("the turn: %d %s", code, out)
	}
	r := lastRoute(s)
	if len(r.Tries) != 2 || r.Tries[0].Status != 429 || r.Tries[0].Fail != failQuota || r.Tries[0].Rest == nil {
		t.Fatalf("the used-up try: %+v", r.Tries)
	}
	if d := time.Until(r.Tries[0].Rest.Until); d < 14*time.Minute || d > 15*time.Minute {
		t.Fatalf("rests %v, not the 15 minutes a used-up plan takes", d)
	}
	if *askedUsage != 1 {
		t.Fatalf("the account's usage was asked again %d times, once as it was", *askedUsage)
	}
	if _, ok := restOf("gemini@u@example.com"); !ok {
		t.Fatal("gemini@u@example.com doesn't rest for a plan used up")
	}
}

// rests is what rests now, to say it when nothing should.
func rests() map[string]time.Time {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	out := map[string]time.Time{}
	for k, v := range restingUntil.m {
		if v.After(time.Now()) {
			out[k] = v
		}
	}
	return out
}

// antigravityQuota is Antigravity's 429 when the plan's own allowance on the
// model is used up: it names the quota and when it resets, which the refusal
// of #666 never does.
const antigravityQuota = `{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after 3h19m30s.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED","domain":"cloudcode-pa.googleapis.com"}]}}`

// directTurn is a Claude Desktop chat on Antigravity's model itself, not a
// group: the one account is the last left to ask (#1425).
func directTurn(system string, stream bool) string {
	return `{"model":"gemini/m","max_tokens":100,"stream":` + fmt.Sprint(stream) + `,"system":` + quote(system) + `,"messages":[{"role":"user","content":"hi"}]}`
}

// Antigravity's 429 for a model's quota used up says when it is back,
// "Your quota will reset after 3h19m30s.", and the account rests that long:
// read as a quota that says nothing, it rested 15 minutes, and the account
// first in order was asked again, and refused, every quarter of an hour
// while the next ticked one had all its quota left (Dani Ariyanto on
// Discord, 10-24: OpenCode on Gemini 3.8 Flash, seven accounts).
func TestAntigravityQuotaRestsUntilItsReset(t *testing.T) {
	var asked []string
	s, _ := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		asked = append(asked, who)
		if who == "u1@example.com" {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, antigravityQuota)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"from u2"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}`))
	})
	turn := func(n int) (int, string) {
		body := fmt.Sprintf(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"system","content":"You are opencode, an interactive CLI tool."},{"role":"user","content":"hi %d"}]}`, n)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	if code, out := turn(1); code != 200 || !strings.Contains(out, "from u2") || !slices.Equal(asked, []string{"u1@example.com", "u2@example.com"}) {
		t.Fatalf("the turn: %d %s, asked %v", code, out, asked)
	}
	r := lastRoute(s)
	if len(r.Tries) != 2 || r.Tries[0].Fail != failQuota || r.Tries[0].Rest == nil {
		t.Fatalf("the used-up try: %+v", r.Tries)
	}
	want := 3*time.Hour + 19*time.Minute + 30*time.Second
	if d := time.Until(r.Tries[0].Rest.Until); r.Tries[0].Rest.By != "resets" || d < want-time.Minute || d > want {
		t.Fatalf("u1 rests %v by %q, not the %v its quota resets after", d, r.Tries[0].Rest.By, want)
	}
	asked = nil
	if code, _ := turn(2); code != 200 || !slices.Equal(asked, []string{"u2@example.com"}) {
		t.Fatalf("the next turn: %d, asked %v", code, asked)
	}

	for _, c := range []struct {
		body string
		want time.Duration
	}{
		{antigravityQuota, want},
		{`{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after 45m2s.","status":"RESOURCE_EXHAUSTED"}}`, 45*time.Minute + 2*time.Second},
		{`{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after 26s.","status":"RESOURCE_EXHAUSTED"}}`, 26 * time.Second},
		{`{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after 155h2m1s.","status":"RESOURCE_EXHAUSTED"}}`, 155*time.Hour + 2*time.Minute + time.Second},
		{`{"error":{"code":429,"message":"Your quota will reset after 200h0m0s.","status":"RESOURCE_EXHAUSTED"}}`, 0}, // past longestWritten
		{`{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after ","status":"RESOURCE_EXHAUSTED"}}`, 0},
		{spentQuota, 0},
	} {
		if got := provider.ResetInterval([]byte(c.body)); got != c.want {
			t.Errorf("%s: %v, want %v", c.body, got, c.want)
		}
	}
}
