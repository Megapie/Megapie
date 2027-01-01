package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// settledCounted is the hash of what a cold start keeps of the fixture's
// settled days, under settledCountVersion. A change that counts them
// otherwise changes it: raise settledCountVersion and set this to the new
// hash in the same commit.
const settledCounted = "b72d959f14ae964dbdd36966322134a48fe17800d38948a8bb5a8e1db3f734f8"

// The settled days, a page's cells and Codex's effort are kept on disk
// under settledCountVersion, not under this package's source: an upgrade
// that changes the source and counts the same keeps them, and every
// user's next start pairs only the last days (#2278). One that counts a
// row otherwise has to raise it, or a start reads the old counts: this
// fails then.
func TestSettledCountedAsVersioned(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))
	for i, days := range []int{40, 20, 10, 5, 0} {
		id := string(rune('a' + i))
		at := now.AddDate(0, 0, -days).Add(-time.Hour)
		path := filepath.Join(sessions.CodexDir(), "sessions", at.Format("2006/01/02"), "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
		effort := []string{"low", "high", "medium", "low", "xhigh"}[i]
		writeCodexCall(t, path, id, "s"+id, `"vscode"`, "resp-"+id, "m", effort, at, 100+i, 10+i)
		Append(Record{Time: at.Add(time.Minute), Agent: "codex", Provider: "openai", Model: "m", Input: 100 + i, Output: 10 + i, CacheRead: 7 * i, Status: 200, ResponseID: "resp-" + id, Session: "s" + id})
	}
	Append(Record{Time: now.AddDate(0, 0, -30), Agent: "claude", Provider: "openai", Model: "m", Input: 40, Output: 20, CacheRead: 300, CacheWrite: 50, Status: 200, UpBytes: 2400, DownBytes: 800, ImageFilesSaved: 300})
	Append(Record{Time: now.AddDate(0, 0, -25), Agent: "claude", Provider: "openai", Model: "m", Input: 9, Status: 500})
	Append(Record{Time: now.AddDate(0, 0, -24), Agent: "pi", Provider: "openai", Model: "m", Wire: "vendor-deployment", Served: "vendor-deployment", Input: 1300, Output: 700, Millis: 2300, TTFT: 80, Status: 200})
	// one the user listed m by, and lists nothing by since
	Append(Record{Time: now.AddDate(0, 0, -23), Agent: "pi", Provider: "openai", Model: "fast", Wire: "m", Input: 500, Output: 200, Millis: 900, TTFT: 60, Status: 200})
	// a router's call, ranked by the model it picked
	Append(Record{Time: now.AddDate(0, 0, -22), Agent: "pi", Provider: "fireworks-nexus", Model: "auto", Served: "accounts/fireworks/models/glm-5p3", Input: 1000, Output: 300, Millis: 3000, TTFT: 500, Status: 200})
	// one CC Switch's history had, which its session file has too
	at := now.AddDate(0, 0, -21)
	writeCodexCall(t, filepath.Join(sessions.CodexDir(), "sessions", at.Format("2006/01/02"), "rollout-"+at.Format("2006-01-02T15-04-05")+"-ccs.jsonl"), "ccs", "sccs", `"cli"`, "resp-ccs", "m", "low", at, 800, 90)
	Append(Record{Time: at.Add(-time.Minute), Agent: "codex", Provider: "cc-switch-usage", Model: "m", Input: 800, Output: 90, Status: 200, RequestID: "cc-switch:1", Source: SourceReported})
	codexEffort.Lock()
	codexEffort.periods = map[Period]*effortEntry{}
	codexEffort.Unlock()
	codexEffortBuilding.Lock()
	effortOlds = map[Period]*effortOld{}
	codexEffortBuilding.Unlock()
	restart := func() {
		requestCache.Lock()
		requestCache.parts, requestCache.pageOld, requestCache.pairs, requestCache.pages = nil, nil, nil, map[pageKey]RequestPage{}
		requestCache.heatParts, requestCache.heatOld, requestCache.heats = nil, nil, nil
		requestCache.Unlock()
	}
	restart()
	t.Cleanup(restart)
	reader := Filter{Zone: time.UTC}
	QueryPage(All, reader, 0, 1)
	HeatmapOf(reader)

	read := func(path string, v any) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	var pages []pageDiskEntry
	var heat heatDiskEntry
	var efforts []effortDiskEntry
	read(pageDiskPath(), &pages)
	read(heatDiskPath(), &heat)
	// CodexModelEffort can also cache a page in the host's time zone.
	CodexModelEffort(All)
	read(effortDiskPath(), &efforts)
	var effort effortDiskEntry
	if len(efforts) > 0 {
		effort = efforts[0]
	}
	// when and under what they were counted, not how; and the cells in
	// one order, as a first build a few weeks at a time adds them up in
	// another
	for i := range pages {
		pages[i].Key, pages[i].At, pages[i].Cut, pages[i].Since = "", time.Time{}, time.Time{}, time.Time{}
		slices.SortFunc(pages[i].Cells, func(a, b pageDiskCell) int {
			x, _ := json.Marshal(a)
			y, _ := json.Marshal(b)
			return bytes.Compare(x, y)
		})
	}
	if len(pages) == 0 || len(heat.Days) == 0 || len(effort.Sums) == 0 {
		t.Fatalf("kept %d pages, %d days, %d threads' effort", len(pages), len(heat.Days), len(effort.Sums))
	}
	b, err := json.Marshal([]any{pages, heat.Days, effort.Sums})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != settledCounted {
		t.Fatalf("the settled days are counted otherwise (%s): raise settledCountVersion (%q) and set settledCounted to %q\n%s", settledCounted, settledCountVersion, got, b)
	}
}
