//go:build !nogui

package tray

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

func routingPanel(t *testing.T, initial []gateway.Route) (*ui.Tester, chan<- []gateway.Route) {
	t.Helper()
	next := make(chan []gateway.Route, 4)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/magpie/trace" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Has("wait") {
			select {
			case initial = <-next:
			case <-r.Context().Done():
				return
			}
		}
		seq := initial[0].Seq
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		var changes []gateway.Route
		ids := make([]int64, len(initial))
		for i := range initial {
			ids[i] = initial[i].ID
			if initial[i].Seq > after {
				changes = append(changes, initial[i])
			}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"object": "trace", "seq": seq, "ids": ids, "routes": changes}); err != nil && r.Context().Err() == nil {
			t.Error(err)
		}
	}))
	t.Cleanup(peer.Close)
	t.Setenv("MAGPIE_ADDR", peer.Listener.Addr().String())
	panel := ui.NewTester(func() { (&host{}).panelView("", "light", 100) }, 440, 560)
	t.Cleanup(panel.Close)
	waitForPanelText(t, panel, initial[0].Model)
	return panel, next
}

func TestQuickPanelPlaysRetryAndReply(t *testing.T) {
	a := gateway.Weighed{ID: "primary/a", Provider: "primary", Name: "Relay", Who: "a", Kind: "key"}
	b := gateway.Weighed{ID: "backup/b", Provider: "backup", Name: "Backup", Who: "b", Kind: "key"}
	first := gateway.Route{ID: 1, Seq: 1, Model: "history", Agent: "codex", Order: []gateway.Weighed{a}, Tries: []gateway.Try{{ID: a.ID, Status: 200, Done: true}}, Done: true, Status: 200}
	panel, next := routingPanel(t, []gateway.Route{first})
	before := panel.Image()
	panel.Advance(300 * time.Millisecond)
	if !bytes.Equal(before.Pix, panel.Image().Pix) {
		t.Error("replayed a completed request on open")
	}
	firstPos, _ := panel.Find("Relay")
	retry := gateway.Route{ID: 2, Seq: 2, Model: "quick-retry", Agent: "codex", Order: []gateway.Weighed{a, b}, Tries: []gateway.Try{
		{ID: a.ID, Done: true, Status: 429, Fail: "rate"}, {ID: b.ID, Done: true, Status: 200},
	}, Status: 200, Done: true}
	next <- []gateway.Route{retry, first}
	waitForPanelText(t, panel, retry.Model)
	relay, ok := panel.Find("Relay")
	backup, found := panel.Find("Backup")
	if !ok || !found || relay.Y >= backup.Y || relay.X != firstPos.X {
		t.Errorf("request displaced the existing provider: %v → %v, backup %v", firstPos, relay, backup)
	}
	startTime := panel.Now()
	seek := func(ms int) { panel.Advance(time.Duration(ms)*time.Millisecond - panel.Now().Sub(startTime)) }
	dot := func(at int, name string, want color.RGBA, left bool) {
		t.Helper()
		seek(at)
		img := panel.Image()
		pixels := 0
		start := int(backup.X) - 56
		if left {
			start -= 78
		}
		for x := start; x < start+39; x++ {
			for y := 120; y <= 210; y++ {
				if img.RGBAAt(x, y) == want {
					pixels++
				}
			}
		}
		if pixels < 12 {
			t.Errorf("%s: no moving dot of %v on the wire (%d pixels)", name, want, pixels)
		}
	}
	checkFailure := func(panel *ui.Tester) {
		t.Helper()
		relay, ok := panel.Find("Relay")
		if !ok {
			t.Fatal("missing failed provider")
		}
		mark := panel.Image()
		bottom := 0
		for x := int(relay.X) - 14; x < int(relay.X); x++ {
			for y := int(relay.Y + relay.H/2); y < int(relay.Y+relay.H/2)+5; y++ {
				c := mark.RGBAAt(x, y)
				if c.R > 150 && c.G < 110 && c.B < 110 {
					bottom++
				}
			}
		}
		if bottom < 3 {
			t.Errorf("failed provider missing the lower arms of its cross: %d red pixels", bottom)
		}
	}
	checkFailure(panel)
	codex := color.RGBA{0x85, 0x8a, 0xd7, 255}
	green := color.RGBA{0x18, 0x9a, 0x58, 255}
	dot(200, "client to hub", codex, true)
	seek(480)
	trail := panel.Image()
	tinted := false
	for y := 120; y <= 210; y++ {
		c := trail.RGBAAt(int(backup.X)-117, y)
		if int(c.B)-int(c.R) > 10 {
			tinted = true
		}
	}
	if !tinted {
		t.Error("the incoming wire went dark abruptly as the dot left the hub")
	}
	dot(645, "hub to primary", codex, false)
	dot(1280, "rate-limited try returns", color.RGBA{0xc1, 0x32, 0x32, 255}, false)
	dot(1730, "retry on backup", codex, false)
	dot(2180, "answer to hub", green, false)
	dot(2590, "answer to client", green, true)
	panel.Advance(time.Second)
	idle := panel.Image()
	panel.Advance(320 * time.Millisecond)
	if !bytes.Equal(idle.Pix, panel.Image().Pix) {
		t.Error("finished requests kept moving")
	}
	clickPanel(t, panel, "Usage")
	reopened, _ := routingPanel(t, []gateway.Route{retry, first})
	checkFailure(reopened)
}

func TestQuickPanelRouteShowsOnePlacePerProvider(t *testing.T) {
	a := gateway.Weighed{ID: "relay/a", Provider: "relay", Name: "Relay", Who: "first", Kind: "key"}
	b := gateway.Weighed{ID: "relay/b", Provider: "relay", Name: "Relay", Who: "second", Kind: "key"}
	r := gateway.Route{ID: 1, Seq: 1, Agent: "codex", Model: "one", Order: []gateway.Weighed{a, b}, Tries: []gateway.Try{{ID: a.ID, Done: true, Status: 200}}, Done: true, Status: 200}
	active := gateway.Route{ID: 2, Seq: 2, Agent: "codex", Model: "two", Order: r.Order, Tries: []gateway.Try{{ID: b.ID}}}
	panel, _ := routingPanel(t, []gateway.Route{active, r})
	if !panel.HasExactText("second") || panel.HasExactText("first") || !panel.HasExactText("Relay · first") {
		t.Errorf("two accounts took two places on the diagram: %q", panel.Texts())
	}
	panel.Advance(1100 * time.Millisecond)
	aFrame := panel.Image()
	panel.Advance(480 * time.Millisecond)
	if bytes.Equal(aFrame.Pix, panel.Image().Pix) {
		t.Error("no visible activity while awaiting an answer")
	}
	panel.SetReduceMotion(true)
	panel.Frame()
	still := panel.Image()
	panel.Advance(400 * time.Millisecond)
	if !bytes.Equal(still.Pix, panel.Image().Pix) {
		t.Error("routing moved with Reduce Motion enabled")
	}
}

func TestQuickPanelRoutingWaitsForAProvider(t *testing.T) {
	prev := gateway.Route{ID: 1, Seq: 1, Agent: "claude", Model: "history", Done: true, Status: 200}
	panel, next := routingPanel(t, []gateway.Route{prev})
	r := gateway.Route{ID: 2, Seq: 2, Agent: "codex", Client: "desk", ClientName: "Studio", Model: "new-request", Provider: "group", Phase: "queue"}
	next <- []gateway.Route{r, prev}
	waitForPanelText(t, panel, r.Model)
	if !panel.HasExactText("queued…") || !panel.HasExactText("Codex · Studio") || !panel.HasExactText(prev.Model) {
		t.Errorf("client, queue or prior request missing: %v", panel.Texts())
	}
	panel.Advance(1200 * time.Millisecond)
	r.Seq++
	r.Phase = ""
	r.Order = []gateway.Weighed{{ID: "relay", Provider: "relay", Name: "Relay", Model: "fast"}}
	r.Tries = []gateway.Try{{ID: "relay"}}
	next <- []gateway.Route{r, prev}
	waitForPanelText(t, panel, "Relay")
	panel.Advance(600 * time.Millisecond)
	r.Seq++
	r.Status, r.Done, r.Canceled = 499, true, true
	next <- []gateway.Route{r, prev}
	waitForPanelText(t, panel, "Canceled")
	panel.Advance(2 * time.Second)
	still := panel.Image()
	panel.Advance(360 * time.Millisecond)
	if !bytes.Equal(still.Pix, panel.Image().Pix) || panel.FrameRequested() {
		t.Error("canceled request still looks active")
	}
}

func TestQuickPanelRecoversAfterRouteFeedBreaks(t *testing.T) {
	var read atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("wait") {
			if read.Load() == 1 {
				http.Error(w, "gone", http.StatusServiceUnavailable)
				return
			}
			<-r.Context().Done()
			return
		}
		n := read.Add(1)
		fmt.Fprintf(w, `{"object":"trace","seq":1,"routes":[{"id":1,"seq":1,"model":"request-%d","done":%t}]}`, n, n > 1)
	}))
	defer peer.Close()
	t.Setenv("MAGPIE_ADDR", peer.Listener.Addr().String())
	panel := ui.NewTester(func() { (&host{}).panelView("", "light", 100) }, 440, 560)
	defer panel.Close()
	waitForPanelText(t, panel, "Retry")
	clickPanel(t, panel, "Retry")
	waitForPanelText(t, panel, "request-2")
	if panel.HasText("request-1") || panel.HasText("Retry") {
		t.Errorf("stale state after retry: %v", panel.Texts())
	}
}

func TestQuickPanelReportsTheUpstream(t *testing.T) {
	r := gateway.Route{ID: 9, Seq: 9, Agent: "codex", Model: "requested", Status: 200, Done: true,
		Order: []gateway.Weighed{{ID: "pool", Provider: "relay", Name: "Relay", Model: "fast"}, {ID: "pool", Provider: "relay", Name: "Relay", Model: "deep"}},
		Tries: []gateway.Try{{ID: "pool", Model: "deep", Done: true, Status: 200, Served: "real", Swapped: true, Upstream: "North"}}}
	panel, _ := routingPanel(t, []gateway.Route{r})
	if !panel.HasText("served real") || !panel.HasText("Upstream: North") || !panel.HasText("Relay · deep") {
		t.Fatalf("lost routing detail: %v", panel.Texts())
	}
}

func TestQuickPanelLongAccountDoesNotAddEmptyLine(t *testing.T) {
	row := func(id int64, model, account string) gateway.Route {
		return gateway.Route{ID: id, Seq: id, Agent: "codex", Model: model, Order: []gateway.Weighed{{ID: "relay", Provider: "relay", Name: "Relay", Who: account, Kind: "account"}}, Tries: []gateway.Try{{ID: "relay"}}}
	}
	panel, _ := routingPanel(t, []gateway.Route{row(3, "alpha", "Product development and operations - office account in the north region"), row(2, "beta", "home"), row(1, "gamma", "dev")})
	a, first := panel.Find("alpha")
	b, second := panel.Find("beta")
	c, third := panel.Find("gamma")
	if !first || !second || !third || b.Y-a.Y > c.Y-b.Y+1 {
		t.Errorf("extra line between requests without totals: %v %v %v", a, b, c)
	}
}

func TestQuickPanelKeepsLiveRequestInSight(t *testing.T) {
	active := gateway.Route{ID: 1, Seq: 1, Agent: "codex", Model: "long-stream", Provider: "relay", Tries: []gateway.Try{{ID: "relay"}}}
	panel, next := routingPanel(t, []gateway.Route{active})
	var batch []gateway.Route
	for n := int64(7); n >= 2; n-- {
		batch = append(batch, gateway.Route{ID: n, Seq: n, Agent: "claude", Model: fmt.Sprintf("quick-%d", n),
			Order: []gateway.Weighed{{ID: "work", Provider: "team", Name: "Model Router", Kind: "account", Who: "Customer success team / West coast"}},
			Tries: []gateway.Try{{ID: "work", Status: 200, Done: true}}, Tokens: 1725, Millis: 3456, Done: true, Status: 200})
	}
	next <- append(batch, active)
	waitForPanelText(t, panel, "quick-7")
	checkHeader := func() {
		t.Helper()
		texts := panel.Texts()
		if i := slices.Index(texts, word("Open Routing")); i < 1 || texts[i-1] != word("tokens") {
			t.Errorf("expected today's totals followed by Open Routing, got %q", texts)
		}
	}
	checkHeader()
	if !panel.HasExactText(active.Model) || panel.HasExactText("quick-2") || !panel.HasExactText("quick-3") {
		t.Errorf("expected stream and five newest replies: %q", panel.Texts())
	}
	visible := 0
	for _, a := range panel.AccessAll() {
		if a.Role == ui.RoleButton && strings.Contains(a.Name, "quick-") && !a.Bounds.Empty() && a.Bounds.H == a.UnclippedBounds.H {
			visible++
		}
	}
	if visible != 5 {
		t.Errorf("expected all five completed requests above the footer, got %d", visible)
	}
	active.Seq, active.Done, active.Status = 8, true, 200
	next <- append([]gateway.Route{active}, batch...)
	waitForPanelText(t, panel, "quick-2")
	checkHeader()
	if panel.HasExactText(active.Model) {
		t.Errorf("old stream still pinned after completion: %q", panel.Texts())
	}
}

func TestQuickPanelRespectsAppReduceMotion(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := settings.Load()
	cfg.ReduceMotion = true
	if err := settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	panel, _ := routingPanel(t, []gateway.Route{{ID: 1, Seq: 1, Agent: "codex", Model: "still", Provider: "relay", Tries: []gateway.Try{{ID: "relay"}}}})
	before := panel.Image()
	panel.Advance(310 * time.Millisecond)
	if !bytes.Equal(before.Pix, panel.Image().Pix) || panel.FrameRequested() {
		t.Error("live request animated despite Reduce Motion in MegaPie")
	}
}
