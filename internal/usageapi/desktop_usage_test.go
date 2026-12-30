package usageapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

func desktopCalls(t *testing.T) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	now := time.Now()
	for i := range 180 {
		usage.Append(usage.Record{
			Time: now.Add(-time.Minute * time.Duration(180-i)), RouteID: int64(1 + i),
			Status: 200, Agent: "codex", Provider: "sandbox", Model: "demo",
			Input: 30, Output: 3, Session: fmt.Sprintf("local-%05d", i),
		})
	}
}

func TestOverviewOnlyCountsSessions(t *testing.T) {
	desktopCalls(t)
	page := PageIn(usage.All, nil)
	data, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Overview of %d sessions: %d bytes", page.SessionCount, len(data))
	if page.SessionCount != 180 || page.Calls != 180 || len(page.Sessions) != 0 {
		t.Errorf("overview got %d calls, %d sessions, %d details; want 180, 180, 0", page.Calls, page.SessionCount, len(page.Sessions))
	}
	full := State(usage.All)
	if full.SessionCount != 180 || len(full.Sessions) != 180 || full.Input != page.Input || full.Output != page.Output {
		t.Errorf("full summary after overview got %d sessions (%d details) input=%d output=%d", full.SessionCount, len(full.Sessions), full.Input, full.Output)
	}
}

func TestLedgerOnlyResendsChangedCharts(t *testing.T) {
	desktopCalls(t)
	page := func(offset int, f usage.Filter, have string) LedgerHere {
		t.Helper()
		l, err := LedgerPageOf(t.Context(), usage.All, f, offset, 50, nil)
		if err != nil {
			t.Fatal(err)
		}
		here := LedgerHere{Ledger: l}
		var raw bytes.Buffer
		if err := here.WriteJSON(&raw, have); err != nil {
			t.Fatal(err)
		}
		var result LedgerHere
		if err := json.Unmarshal(raw.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		t.Logf("offset=%d, %d calls, %d bytes", result.Offset, result.Calls, raw.Len())
		return result
	}
	first := page(0, usage.Filter{}, "")
	if first.ChartKey == "" || len(first.Series) == 0 || len(first.By["model"]) != 1 {
		t.Errorf("first page has key %q, %d buckets, %d models", first.ChartKey, len(first.Series), len(first.By["model"]))
	}
	next := page(50, usage.Filter{}, first.ChartKey)
	if next.ChartKey != first.ChartKey || len(next.Series) != 0 || len(next.By) != 0 || len(next.ChartBy) != 0 || next.Calls != 180 || len(next.Rows) != 50 || next.Rows[0].RouteID != 130 {
		t.Errorf("second page has %d buckets, %d dimensions, %d calls, %d rows", len(next.Series), len(next.By), next.Calls, len(next.Rows))
	}
	standalone := page(50, usage.Filter{}, "")
	if len(standalone.Series) == 0 || len(standalone.By["model"]) != 1 {
		t.Error("opening page two on its own lost the chart")
	}
	filtered := page(0, usage.Filter{Agent: "claude"}, first.ChartKey)
	if filtered.ChartKey == first.ChartKey || filtered.Calls != 0 || len(filtered.Rows) != 0 {
		t.Error("changing the filter did not replace the chart")
	}
	usage.Append(usage.Record{Time: time.Now(), RouteID: 181, Agent: "codex", Provider: "sandbox", Model: "latest", Status: 200, Input: 10, Output: 1, Session: "new"})
	changed := page(50, usage.Filter{}, first.ChartKey)
	if changed.ChartKey == first.ChartKey || len(changed.Series) == 0 || len(changed.By["model"]) != 2 || changed.Calls != 181 || len(changed.Rows) != 50 || changed.Rows[0].RouteID != 131 {
		t.Errorf("changed page has %d buckets, %d models, %d calls, %d rows", len(changed.Series), len(changed.By["model"]), changed.Calls, len(changed.Rows))
	}
}
