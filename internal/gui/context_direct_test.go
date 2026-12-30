package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settingsapi"
	"github.com/yetone/magpie/internal/usage"
	"github.com/yetone/magpie/internal/usageapi"
)

func TestContextDirectUsageOnly(t *testing.T) {
	h := sandboxHome(t)
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	dir := filepath.Join(h, ".claude", "projects", "-work")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(`{"anthropic":{"id":"anthropic","name":"Anthropic","models":{"claude-opus-5-5":{"id":"claude-opus-5-5","name":"Claude","limit":{"context":200000,"output":10000}}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	now := time.Now()
	line := func(at time.Time, id string) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"sessionId":"session-private","uuid":%q,"requestId":"req_%s","message":{"id":%q,"role":"assistant","content":[{"type":"text","text":"private-text"}],"model":"claude-opus-5-5","usage":{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":50,"cache_read_input_tokens":150}}}`+"\n", at.Format(time.RFC3339Nano), id, id, id)
	}
	if err := os.WriteFile(filepath.Join(dir, "session-private.jsonl"), []byte(strings.Replace(line(now.AddDate(0, 0, -10), "prev"), `"input_tokens":100`, `"input_tokens":30`, 1)+line(now, "today")+line(now, "routed")), 0600); err != nil {
		t.Fatal(err)
	}
	usage.Append(usage.Record{Time: now, Agent: "claude", Provider: "anthropic", Model: "claude-opus-5-5", Status: 200, RequestID: "req_routed", Input: 8, Output: 3})
	mux := http.NewServeMux()
	contextRoutesAPI(mux)
	for _, tc := range []struct{ days, calls int }{{1, 1}, {7, 1}, {30, 2}} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", fmt.Sprint("/api/context?days=", tc.days), nil))
		var got struct {
			Direct []struct {
				Agent                                       string
				Calls, Input, Output, CacheRead, CacheWrite int
			}
			Agents, Sessions []json.RawMessage
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(rec.Body.String(), "analysis") || strings.Contains(rec.Body.String(), "private") || len(got.Agents)+len(got.Sessions) != 0 {
			t.Fatal("local transcript or session reached gateway analytics")
		}
		if len(got.Direct) != 1 {
			t.Errorf("%d days: expected one direct agent, got %d", tc.days, len(got.Direct))
			continue
		}
		a := got.Direct[0]
		if a.Agent != "claude" || a.Calls != tc.calls || a.Input != 100+30*(tc.calls-1) || a.Output != 20*tc.calls || a.CacheRead != 150*tc.calls || a.CacheWrite != 50*tc.calls {
			t.Errorf("%d days: %+v", tc.days, a)
		}
	}
	day, err := usageapi.SpanOf(now.AddDate(0, 0, -29).Format(time.DateOnly), now.Format(time.DateOnly), time.Local)
	if err != nil || len(day.Agents) != 1 || day.Agents[0].ID != "claude" || day.Calls != 3 || day.Input != 138 || day.Output != 43 || day.CacheRead != 300 || day.CacheWrite != 100 {
		t.Errorf("monthly usage: %+v, %v", day.DayTotals, err)
	}

	overview := usageapi.PageAllIn(usage.Month, time.Local)
	if overview.Calls != 3 || len(overview.Sessions) != 0 {
		t.Errorf("mixed overview has %d calls and %d listed sessions", overview.Calls, len(overview.Sessions))
	}
	page := usageapi.LedgerPage(usage.Month, usage.Filter{Through: usage.SourceSession}, 0, 10)
	b, err := json.Marshal(page.Rows)
	if err != nil || len(page.Rows) != 2 || strings.Contains(string(b), "session-private") {
		t.Error("request list must have two rows without local session IDs")
	}

	for _, on := range []bool{true, false} {
		if _, _, err := settingsapi.Apply([]byte(fmt.Sprintf(`{"theme":"light","directContext":%t}`, on)), false); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/context?days=30", nil))
		var got struct {
			Direct []struct {
				Calls    int
				Analysis *struct {
					Median, Growth int
					PeakFill       float64
				}
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Direct) != 1 || got.Direct[0].Calls != 2 || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("unexpected direct response %s", rec.Body.String())
		}
		a := got.Direct[0].Analysis
		if (a != nil) != on || on && (a.Median != 300 || a.Growth != 70 || a.PeakFill != 300.0/200000) {
			t.Errorf("analysis on=%v, got %+v", on, a)
		}
	}
}

func TestDirectGrowthByThread(t *testing.T) {
	sandboxHome(t)
	now := time.Now()
	prev := usage.LogCalls
	t.Cleanup(func() { usage.LogCalls = prev })
	usage.LogCalls = func(time.Time) []sessions.Call {
		var cs []sessions.Call
		for i, n := range []int{400, 10000, 200, 300, 100} {
			thread := "one"
			if i%2 != 0 {
				thread = "two"
			}
			cs = append(cs, sessions.Call{Time: now.Add(-time.Duration(i) * time.Minute), Agent: "codex", Session: "shared", ThreadID: thread, Model: "demo-4k", Tokens: sessions.Tokens{Input: n}})
		}
		return cs
	}
	got := directCards(usage.Week, now, true)
	if len(got) != 1 || got[0].Calls != 5 || got[0].Analysis == nil {
		t.Fatalf("direct context: %+v", got)
	}
	a := got[0].Analysis
	if a.Growth != 200 || a.Median != 300 || a.PeakFill != 0.1 {
		t.Errorf("unexpected window or growth across threads: %+v", a)
	}
}
