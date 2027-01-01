package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// The calls imported from CC Switch's history are in the log, as the import
// wrote them, and the agents' session files, which weren't read then, have the
// same calls. Every page counts each once: the import's, at CC Switch's cost.
// What only a session file has is counted beside them, however near in time or
// alike in size, and so is what the gateway served.
func TestCCSwitchHistoryCountedOnceBesideSessionFiles(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local))
	at := now.Add(-3 * time.Hour)
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.Local) // one CC Switch had summed up

	imported := func(rid string, when time.Time, in, out, cr, cw int) string {
		return fmt.Sprintf(`{"t":%q,"agent":"claude","provider":"cc-switch-usage","providerAccount":"p","model":"m","in":%d,"out":%d,"cache_read":%d,"cache_write":%d,"ms":1500,"status":200,"rid":%q,"session":"s1","source":"reported","cost":0.25}`+"\n",
			when.UTC().Truncate(time.Second).Format(time.RFC3339), in, out, cr, cw, rid)
	}
	log := imported("cc-switch:same", at, 75_000, 31_250, 290_000, 10_000) +
		imported("cc-switch:output", at.Add(30*time.Minute), 2_000, 40, 0, 0) +
		imported("cc-switch:beside", at.Add(time.Hour+20*time.Second), 375_000, 31_250, 0, 0) +
		imported("cc-switch:first", at.Add(2*time.Hour), 250_000, 62_500, 0, 0) +
		imported("cc-switch-day:c:0011223344556677:0", day.Add(12*time.Hour), 500, 100, 0, 0) +
		imported("cc-switch-day:c:0011223344556677:1", day.Add(12*time.Hour), 500, 100, 0, 0)
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	Append(Record{Time: at.Add(time.Hour + 10*time.Second), Agent: "claude", Provider: "openai", Model: "m", Input: 375_000, Output: 31_250, Status: 200, RequestID: "req_gateway"})

	files := map[string]string{}
	said := func(session, entry, rid string, when time.Time, in, out, cr, cw int) {
		line := map[string]any{"type": "assistant", "uuid": "u-" + when.Format(time.TimeOnly), "timestamp": when.UTC().Format(time.RFC3339Nano), "sessionId": session, "cwd": "/work/app", "entrypoint": entry,
			"message": map[string]any{"id": "msg-" + when.Format(time.TimeOnly), "type": "message", "role": "assistant", "model": "m", "content": []any{map[string]any{"type": "text", "text": "hi"}},
				"usage": map[string]any{"input_tokens": in, "output_tokens": out, "cache_read_input_tokens": cr, "cache_creation_input_tokens": cw}}}
		if rid != "" {
			line["requestId"] = rid
		}
		b, _ := json.Marshal(line)
		files[session] += string(b) + "\n"
	}
	// in both: as large, split otherwise between fresh and cached; with another
	// count of the output; beside one the gateway served; the first of two
	// alike, from a vendor that names no request; and a summed day's
	said("s1", "cli", "req_same", at.Add(20*time.Second), 85_000, 31_250, 290_000, 0)
	said("s1", "cli", "req_output", at.Add(30*time.Minute+5*time.Second), 2_000, 41, 0, 0)
	said("s1", "cli", "req_gateway", at.Add(time.Hour+10*time.Second), 375_000, 31_250, 0, 0)
	said("s1", "cli", "req_beside", at.Add(time.Hour+40*time.Second), 375_000, 31_250, 0, 0)
	said("s1", "cli", "", at.Add(2*time.Hour), 250_000, 62_500, 0, 0)
	said("s2", "cli", "req_morning", day.Add(8*time.Hour+30*time.Minute), 400, 80, 0, 0)
	said("s3", "claude-desktop", "req_afternoon", day.Add(15*time.Hour), 600, 120, 0, 0)
	// in the session files alone, $1.00 each: near one but of another size, as
	// large as one but past the ten minutes, the second of the two alike, and
	// the day after the summed one
	said("s1", "cli", "req_near", at.Add(time.Minute), 250_000, 62_500, 0, 0)
	said("s1", "cli", "req_later", at.Add(11*time.Minute), 375_000, 31_250, 0, 0)
	said("s1", "cli", "", at.Add(2*time.Hour+5*time.Minute), 250_000, 62_500, 0, 0)
	said("s2", "cli", "req_next_day", day.Add(24*time.Hour+30*time.Minute), 375_000, 31_250, 0, 0)
	for id, lines := range files {
		path := filepath.Join(sessions.ClaudeDir(), "projects", "-work-app", id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// another agent's on the summed day, $1.00
	when := day.Add(15 * time.Hour)
	writeCodexCall(t, filepath.Join(sessions.CodexDir(), "sessions", when.Format("2006/01/02"), "rollout-"+when.Format("2006-01-02T15-04-05")+"-c1.jsonl"),
		"c1", "c1", `"cli"`, "resp_1", "m", "high", when, 375_000, 31_250)

	// 6 imported at $0.25, the gateway's 1 and the files' own 5 at $1.00
	const calls, cost = 6 + 1 + 5, 6*0.25 + 1*1.00 + 5*1.00
	check := func(page string, gotCalls int, gotCost float64) {
		t.Helper()
		if gotCalls != calls || math.Abs(gotCost-cost) > 1e-9 {
			t.Errorf("%s: %d calls, $%.2f; want %d, $%.2f", page, gotCalls, gotCost, calls, cost)
		}
	}
	overview := SummarizeAllTopIn(All, 0, nil)
	check("Overview", overview.Calls, overview.Cost)
	page := QueryPage(All, Filter{}, 0, 50)
	check("Requests", page.Total, page.Sum.Cost)
	if page.Reported.Calls != 6 || page.Through.Calls != 1 || page.Direct.Calls != 5 {
		t.Errorf("Requests by source: %d reported, %d through the gateway, %d not; want 6, 1 and 5", page.Reported.Calls, page.Through.Calls, page.Direct.Calls)
	}
	ledger := LedgerOf(All, Filter{})
	check("ledger", len(ledger.Rows), ledger.Sum.Cost)
	heatCalls, heatCost := 0, 0.0
	for _, d := range HeatmapOf(Filter{}).Days {
		heatCalls, heatCost = heatCalls+d.Calls, heatCost+d.Cost
	}
	check("heatmap", heatCalls, heatCost)
}
