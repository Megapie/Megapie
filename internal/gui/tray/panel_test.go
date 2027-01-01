//go:build !nogui

package tray

import (
	"bytes"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
	"github.com/yetone/magpie/internal/usageapi"
)

func TestQuickPanelControls(t *testing.T) {
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	for _, tc := range []struct {
		theme string
		zoom  int
	}{{"light", 100}, {"dark", 150}} {
		t.Run(tc.theme, func(t *testing.T) {
			h := &host{}
			scale := float32(tc.zoom) / 100
			panel := ui.NewTester(func() { h.panelView(tc.theme, tc.zoom) }, 440*scale, 560*scale)
			defer panel.Close()

			box := func(key string) ui.Rect {
				t.Helper()
				a, ok := panel.AccessNamed(word(key))
				if !ok || a.Bounds.Empty() || a.Bounds != a.UnclippedBounds {
					t.Errorf("%s missing or clipped: %v of %v", key, a.Bounds, a.UnclippedBounds)
				}
				return a.Bounds
			}
			choose := func(key string) {
				t.Helper()
				if err := panel.Click(word(key)); err != nil {
					t.Fatal(err)
				}
				if !panel.Checked(word(key)) {
					t.Errorf("%s not selected after click", key)
				}
			}
			if !panel.Checked(word("Routing")) {
				t.Error("panel should open on Routing")
			}
			for _, tab := range []string{"Allowances", "Usage", "Routing"} {
				choose(tab)
				tabs := box(tab)
				header := []string{"Refresh", "Open MegaPie", "Settings"}
				if tab == "Routing" {
					header = header[1:]
					if _, ok := panel.Find(word("Refresh")); ok {
						t.Error("Routing shows a refresh button")
					}
				}
				var right float32
				for _, key := range header {
					r := box(key)
					if r.X < right || r.Y+r.H > tabs.Y {
						t.Errorf("%s: misplaced %s %v, expected x >= %g above tabs %v", tab, key, r, right, tabs)
					}
					right = r.X + r.W
				}
				quit := box("Quit")
				if quit.Y < 500*scale || quit.X < 220*scale {
					t.Errorf("%s: Quit outside bottom right: %v", tab, quit)
				}
				for _, a := range panel.AccessAll() {
					if a.Role == ui.RoleButton && a.Name != word("Quit") && a.Bounds.Center().Y >= quit.Y {
						t.Errorf("%s: extra footer button %q", tab, a.Name)
					}
				}
				if tab == "Usage" {
					box("30 days")
					choose("30 days")
				}
			}
		})
	}
}

func TestQuickPanelChartPalette(t *testing.T) {
	cfg := settings.Load()
	was := cfg
	t.Cleanup(func() {
		if err := settings.Save(was); err != nil {
			t.Error(err)
		}
	})
	cfg.Colorblind = true
	if err := settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	var ledger usageapi.Ledger
	ledger.Bucket = "hour"
	totals := usage.Totals{Calls: 2, Input: 1200}
	ledger.By = map[string][]usageapi.Share{"provider": {{Share: usage.Share{ID: "relay", Totals: totals}, Name: "Relay"}}}
	ledger.Series = []usage.SeriesPoint{{Point: usage.Point{Label: "12", Totals: totals}, By: map[string]map[string]usage.Part{"provider": {"relay": {Calls: 2, Tokens: 1200}}}}}
	panel := ui.NewTester(func() {
		ui.Current().SetTheme(ui.LightTheme())
		p := &panel{host: &host{}, icons: map[string]ui.ImageSource{}}
		ui.Column().Style(s.Width(396)).Children(func() { p.chart(ledger, 0, "provider", ui.NewSignal(""), ui.NewSignal("")) })
	}, 396, 225)
	defer panel.Close()
	panelColor(t, panel, color.RGBA{0xd5, 0x5e, 0x00, 255})
}

func TestQuickPanelAllowancePercentFits(t *testing.T) {
	var needed float32
	view := ui.NewTester(func() {
		needed = ui.ShapeText("47%", s.Of(s.FontSize(11), s.FontWeight(s.Semibold)), 0).Width
		quotaMeters(provider.SubscriptionQuota{Windows: []provider.QuotaWindow{{Name: "5h", Used: 47}, {Name: "Weekly", Used: 81}}}, time.Now())
	}, 392, 90)
	defer view.Close()
	if r, ok := view.Find("47%"); !ok || r.W < needed {
		t.Errorf("percentage truncated: %g points for %g points of text", r.W, needed)
	}
}

func TestQuickPanelAllowancePalette(t *testing.T) {
	for _, tt := range []struct {
		dark          bool
		standard, low color.RGBA
	}{
		{false, color.RGBA{0x4f, 0x46, 0xe5, 255}, color.RGBA{0xb4, 0x53, 0x09, 255}},
		{true, color.RGBA{0xa5, 0xb4, 0xfc, 255}, color.RGBA{0xf2, 0xb5, 0x44, 255}},
	} {
		view := ui.NewTester(func() {
			theme := ui.LightTheme()
			if tt.dark {
				theme = ui.DarkTheme()
			}
			ui.Current().SetTheme(theme)
			ui.Column().Style(s.Width(392)).Children(func() {
				quotaMeters(provider.SubscriptionQuota{Windows: []provider.QuotaWindow{{Name: "Daily", Used: 42}, {Name: "Weekly", Used: 93}}}, time.Now())
			})
		}, 392, 90)
		panelColor(t, view, tt.standard)
		panelColor(t, view, tt.low)
		view.Close()
	}
}

func panelColor(t *testing.T, panel *ui.Tester, want color.RGBA) {
	t.Helper()
	img := panel.Image()
	count := 0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if img.RGBAAt(x, y) == want {
				count++
			}
		}
	}
	if count < 100 {
		t.Errorf("expected panel color #%02x%02x%02x on the bars, found %d pixels", want.R, want.G, want.B, count)
	}
}

func TestQuickPanelFollowsServingGateway(t *testing.T) {
	changed := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/magpie/trace" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("wait") != "" {
			if r.URL.Query().Get("after") != "1" {
				<-r.Context().Done()
				return
			}
			close(changed)
		}
		seq := 1
		select {
		case <-changed:
			seq = 2
		default:
		}
		fmt.Fprintf(w, `{"object":"trace","seq":%d,"routes":[{"id":%d,"model":"model-%d","provider":"relay","done":true,"status":200}]}`, seq, seq, seq)
	}))
	defer peer.Close()
	t.Setenv("MAGPIE_ADDR", peer.Listener.Addr().String())
	panel := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
	defer panel.Close()
	waitForPanelText(t, panel, "model-2")
}

func waitForPanelText(t *testing.T, panel *ui.Tester, text string) {
	t.Helper()
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		panel.Frame()
		if panel.HasText(text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("missing %s in %v", text, panel.Texts())
}

func TestQuickPanelReturnsToLastRequestWhileRefreshing(t *testing.T) {
	watching := make(chan struct{})
	stopped := make(chan struct{})
	resume := make(chan struct{})
	var reads atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/magpie/trace" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("wait") != "" {
			if r.URL.Query().Get("after") == "1" {
				close(watching)
				defer close(stopped)
			}
			<-r.Context().Done()
			return
		}
		n := reads.Add(1)
		if n > 1 {
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprintf(w, `{"object":"trace","seq":%d,"routes":[{"id":%d,"model":"recent-%d","provider":"relay","done":true,"status":200}]}`, n, n, n)
	}))
	defer peer.Close()
	t.Setenv("MAGPIE_ADDR", peer.Listener.Addr().String())
	panel := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
	defer panel.Close()
	waitForPanelText(t, panel, "recent-1")
	select {
	case <-watching:
	case <-time.After(3 * time.Second):
		t.Fatal("no live routing updates")
	}
	if err := panel.Click(word("Usage")); err != nil {
		t.Fatal(err)
	}
	if panel.HasText("recent-1") || !panel.HasText(word("Today")) {
		t.Fatalf("expected only Usage, got %v", panel.Texts())
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("hidden Routing kept polling")
	}
	if err := panel.Click(word("Routing")); err != nil {
		t.Fatal(err)
	}
	if !panel.HasText("recent-1") || panel.HasText(word("Loading…")) {
		t.Fatalf("switching back blanked the last request: %v", panel.Texts())
	}
	close(resume)
	waitForPanelText(t, panel, "recent-2")
}

func clickPanel(t *testing.T, panel *ui.Tester, name string) {
	t.Helper()
	if err := panel.Click(name); err != nil {
		t.Fatal(err)
	}
}

func panelQuotaHome(t *testing.T) {
	t.Helper()
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	provider.ForgetRemoteCardsForTest()
	t.Cleanup(provider.ForgetRemoteCardsForTest)
}

func TestQuickPanelRefreshesAnAllowance(t *testing.T) {
	panelQuotaHome(t)
	requested := make(chan string, 4)
	release := make(chan struct{})
	var used atomic.Int32
	used.Store(21)
	var refused, unavailable atomic.Bool
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + provider.RemoteKeyLimitPath:
			fmt.Fprint(w, `{"limited":false,"full":true}`)
			return
		case "POST " + provider.RemoteRefreshPath:
			if refused.Load() {
				http.Error(w, "refresh unavailable", http.StatusServiceUnavailable)
				return
			}
			requested <- r.URL.Query().Get("provider") + "/" + r.URL.Query().Get("user")
			select {
			case <-release:
				used.Store(68)
			case <-r.Context().Done():
				return
			}
		case "GET " + provider.RemoteCardsPath:
			if unavailable.Load() {
				http.Error(w, "offline", http.StatusBadGateway)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"object":"list","data":[{"provider":"codex","name":"Codex","user":"tester","kind":"subscription","windows":[{"name":"5h","used":%d}]}]}`, used.Load())
	}))
	defer peer.Close()
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-test", Chat: peer.URL}); err != nil {
		t.Fatal(err)
	}
	panel := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
	defer panel.Close()
	clickPanel(t, panel, word("Allowances"))
	waitForPanelText(t, panel, "21%")
	name := word("Refresh") + " tester"
	clickPanel(t, panel, name)
	select {
	case target := <-requested:
		if target != "codex/tester" {
			t.Fatalf("wrong account %q", target)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("account refresh never reached peer")
	}
	panel.Advance(time.Second)
	if !panel.HasText("21%") || panel.HasText(word("Loading…")) {
		t.Fatalf("previous allowance disappeared: %q", panel.Texts())
	}
	for _, button := range []string{word("Refresh"), name} {
		a, ok := panel.AccessNamed(button)
		if !ok || !a.Busy || !a.Disabled {
			t.Errorf("%s should show progress and reject repeated clicks while waiting", button)
		}
		panel.ClickAt(a.Bounds.Center())
	}
	panel.Key(ui.Cmd, ui.KeyR)
	if !panel.HasText(word("Refreshing…")) {
		t.Errorf("missing feedback: %q", panel.Texts())
	}
	panel.MoveTo(ui.Point{})
	panel.Advance(time.Second)
	before := panel.Image()
	panel.Advance(140 * time.Millisecond)
	after := panel.Image()
	if bytes.Equal(before.Pix, after.Pix) {
		t.Error("refresh stalled without animating")
	}
	clickPanel(t, panel, word("Routing"))
	if panel.HasText(word("Refreshing…")) {
		t.Fatal("refresh leaked to Routing")
	}
	clickPanel(t, panel, word("Allowances"))
	if !panel.HasText("21%") || !panel.HasText(word("Refreshing…")) {
		t.Fatal(panel.Texts())
	}
	close(release)
	waitForPanelText(t, panel, "68%")
	if len(requested) != 0 {
		t.Fatal("repeat clicks sent another request")
	}
	if a, ok := panel.AccessNamed(name); !ok || a.Busy || a.Disabled || panel.HasText(word("Refreshing…")) {
		t.Errorf("refresh did not finish: %q", panel.Texts())
	}
	if !panel.HasText(word("Allowances refreshed")) {
		t.Error("no confirmation for account refresh")
	}
	refused.Store(true)
	clickPanel(t, panel, name)
	waitForPanelText(t, panel, word("Refresh failed"))
	if !panel.HasText("68%") || panel.HasText(word("Checked just now")) {
		t.Fatalf("failed refresh lost the reading or claimed it was fresh: %q", panel.Texts())
	}
	refused.Store(false)
	clickPanel(t, panel, name)
	waitForPanelText(t, panel, word("Allowances refreshed"))
	used.Store(72)
	panel.Key(ui.Cmd, ui.KeyR)
	waitForPanelText(t, panel, "72%")
	used.Store(73)
	clickPanel(t, panel, word("Refresh"))
	waitForPanelText(t, panel, "73%")
	unavailable.Store(true)
	clickPanel(t, panel, word("Refresh"))
	waitForPanelText(t, panel, word("Refresh failed")+" · ChatGPT · Office")
	if !panel.HasText("73%") {
		t.Fatal("offline provider lost the last reading")
	}
}

func TestQuickPanelUsageRefreshConfirmsEvenUnchanged(t *testing.T) {
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	panel := ui.NewTester(func() { (&host{}).panelView("dark", 100) }, 440, 560)
	defer panel.Close()
	clickPanel(t, panel, word("Usage"))
	waitForPanelText(t, panel, word("No requests today"))
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if a, ok := panel.AccessNamed(word("Refresh")); ok && !a.Disabled {
			break
		}
		time.Sleep(5 * time.Millisecond)
		panel.Frame()
	}
	clickPanel(t, panel, word("Refresh"))
	waitForPanelText(t, panel, word("Usage refreshed"))
	if !panel.HasText(word("No requests today")) || panel.HasText(word("Loading…")) {
		t.Fatalf("refresh emptied Usage: %q", panel.Texts())
	}
	clickPanel(t, panel, word("Routing"))
	if panel.HasText(word("Usage refreshed")) {
		t.Fatal("Usage feedback leaked to Routing")
	}
	clickPanel(t, panel, word("Usage"))
	panel.Advance(11 * time.Second)
	if panel.HasText(word("Loading…")) || panel.HasText(word("Usage refreshed")) || panel.HasText(word("Refreshing…")) {
		t.Fatalf("automatic refresh interrupted Usage: %q", panel.Texts())
	}
}

func TestQuickPanelKeepsReadingsWhileAnotherProviderLoads(t *testing.T) {
	panelQuotaHome(t)
	waiting, release := make(chan struct{}), make(chan struct{})
	addPeer := func(id string, slow bool) {
		t.Helper()
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != provider.RemoteCardsPath {
				http.NotFound(w, r)
				return
			}
			if slow {
				close(waiting)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			fmt.Fprintf(w, `{"object":"list","data":[{"provider":"codex","name":"Codex","user":"%s-user","kind":"subscription","windows":[{"name":"5h","used":33}]}]}`, id)
		}))
		t.Cleanup(peer.Close)
		if err := provider.Save(provider.Provider{ID: id, Name: id, Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-test", Chat: peer.URL}); err != nil {
			t.Fatal(err)
		}
	}
	addPeer("first", false)
	open := func() *ui.Tester {
		p := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
		clickPanel(t, p, word("Allowances"))
		return p
	}
	initial := open()
	waitForPanelText(t, initial, "first-user")
	initial.Close()
	addPeer("later", true)
	panel := open()
	defer panel.Close()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("did not ask the new provider")
	}
	panel.Frame()
	if !panel.HasText("first-user") || panel.HasText(word("Loading…")) || panel.HasText(word("Checked just now")) {
		t.Errorf("known account missing or incorrectly marked fresh: %q", panel.Texts())
	}
	close(release)
	waitForPanelText(t, panel, "later-user")
}

func TestQuickPanelExplainsAccountOnlyRefresh(t *testing.T) {
	panelQuotaHome(t)
	var posts atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + provider.RemoteKeyLimitPath:
			fmt.Fprint(w, `{"limited":false,"full":true}`)
			return
		case "GET " + provider.RemoteCardsPath:
		case "POST " + provider.RemoteRefreshPath:
			if r.URL.Query().Get("provider") != "agy-cli" || r.URL.Query().Get("user") != "demo" {
				t.Errorf("unexpected account %s", r.URL.RawQuery)
			}
			posts.Add(1)
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"object":"list","data":[{"provider":"codex","name":"ChatGPT","user":"saved","windows":[{"name":"5h","used":38}],"asOf":"2026-01-02T10:30:00Z","readDeferred":true},`)
		if posts.Load() == 0 {
			fmt.Fprint(w, `{"provider":"agy-cli","name":"Antigravity CLI","user":"demo","windows":[{"name":"5h","used":21}],"asOf":"2026-01-02T11:30:00Z","readError":"agy's sign-in is due to be renewed. Refresh this account's usage in MegaPie to have agy renew it and read the quota."}]}`)
			return
		}
		fmt.Fprint(w, `{"provider":"agy-cli","name":"Antigravity CLI","user":"demo","windows":[{"name":"5h","used":68}]}]}`)
	}))
	defer peer.Close()
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-test", Chat: peer.URL}); err != nil {
		t.Fatal(err)
	}
	panel := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
	defer panel.Close()
	clickPanel(t, panel, word("Allowances"))
	waitForPanelText(t, panel, "21%")
	reason := word("Refresh to have agy renew its sign-in and read this allowance")
	when := time.Date(2026, 1, 2, 10, 30, 0, 0, time.UTC).Local().Format(word("Jan 2 15:04"))
	if !panel.HasText(reason) || !panel.HasText(word("as of %s, not refreshed this time", when)) || !panel.HasText(word("Checked just now")) {
		t.Errorf("opening must distinguish a saved reading from a renewal: %q", panel.Texts())
	}
	clickPanel(t, panel, word("Refresh"))
	waitForPanelText(t, panel, word("Refresh %s separately", "Antigravity CLI · Office"))
	if posts.Load() != 0 || !panel.HasText("21%") || panel.HasText(word("Allowances refreshed")) {
		t.Fatalf("refresh all should leave renewal to the account: %q", panel.Texts())
	}
	clickPanel(t, panel, reason)
	waitForPanelText(t, panel, "68%")
	if posts.Load() != 1 || panel.HasText(reason) || !panel.HasText("38%") || !panel.HasText(word("Allowances refreshed")) {
		t.Fatalf("account refresh: %d calls, %q", posts.Load(), panel.Texts())
	}
}

func TestQuickPanelRefreshRereadsBalance(t *testing.T) {
	panelQuotaHome(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/balance" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"left":%d}`, requests.Add(1))
	}))
	defer srv.Close()
	if err := provider.Save(provider.Provider{ID: "metered", Name: "Metered", Key: "sk-test", Chat: srv.URL + "/v1", BalanceURL: srv.URL + "/balance", BalancePath: "$left"}); err != nil {
		t.Fatal(err)
	}
	provider.ForgetBalances()
	t.Cleanup(provider.ForgetBalances)
	panel := ui.NewTester(func() { (&host{}).panelView("light", 100) }, 440, 560)
	defer panel.Close()
	clickPanel(t, panel, word("Allowances"))
	waitForPanelText(t, panel, word("Balance")+" · $1.00")
	clickPanel(t, panel, word("Refresh"))
	waitForPanelText(t, panel, word("Allowances refreshed"))
	if requests.Load() != 2 || !panel.HasText(word("Balance")+" · $2.00") {
		t.Fatalf("confirmed without a new balance: %d reads, %q", requests.Load(), panel.Texts())
	}
}

func TestQuickPanelResetClock(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)
	for _, tc := range []struct{ lang, hour, week string }{
		{"en", "10:00 · in 1h", "Jan 2 09:00 · in 7d"},
		{"zh", "10:00 · 1 小时后", "1月2日 09:00 · 7 天后"},
	} {
		if err := settings.Save(settings.Settings{Lang: tc.lang}); err != nil {
			t.Fatal(err)
		}
		if got := resetLabel(now.Add(time.Hour), now); got != tc.hour {
			t.Errorf("one hour: %q, want %q", got, tc.hour)
		}
		if got := resetLabel(now.AddDate(0, 0, 7), now); got != tc.week {
			t.Errorf("next week: %q, want %q", got, tc.week)
		}
	}
}

func TestQuickPanelResetFollowsVisibleTime(t *testing.T) {
	panelQuotaHome(t)
	now := time.Now().Truncate(time.Second)
	at := now.Add(3 * time.Minute)
	var reads atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == provider.RemoteKeyLimitPath {
			fmt.Fprint(w, `{"limited":false,"full":true}`)
			return
		}
		if r.URL.Path != provider.RemoteCardsPath {
			http.NotFound(w, r)
			return
		}
		reads.Add(1)
		fmt.Fprintf(w, `{"object":"list","data":[{"provider":"codex","name":"ChatGPT","user":"demo","readAt":%q,"windows":[{"name":"5h","used":74,"resetsAt":%q},{"name":"weekly","used":28},{"name":"burst","used":56,"resetSecs":25}]}]}`, now.Format(time.RFC3339), at.Format(time.RFC3339))
	}))
	defer peer.Close()
	if err := provider.Save(provider.Provider{ID: "desk", Name: "Desk", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-test", Chat: peer.URL}); err != nil {
		t.Fatal(err)
	}
	p := ui.NewTesterWith(func() { (&host{}).panelView("light", 100) }, 440, 560, ui.TesterOptions{Now: now})
	defer p.Close()
	clickPanel(t, p, word("Allowances"))
	waitForPanelText(t, p, "74%")
	if !p.HasText(word("in %dm", 3)) || !p.HasText("56%") {
		t.Errorf("initial countdown: %q", p.Texts())
	}
	p.Advance(26 * time.Second)
	if p.HasText("56%") || !p.HasText(word("reset at %s, not read since", now.Add(25*time.Second).Format("15:04"))) {
		t.Errorf("missed relative reset: %q", p.Texts())
	}
	p.Advance(34 * time.Second)
	if !p.HasText(word("in %dm", 2)) || !p.HasText("74%") {
		t.Errorf("countdown did not advance: %q", p.Texts())
	}
	clickPanel(t, p, word("Usage"))
	p.Advance(3 * time.Minute)
	clickPanel(t, p, word("Allowances"))
	if !p.HasText(word("reset at %s, not read since", at.Format("15:04"))) || p.HasText("74%") || !p.HasText("28%") || reads.Load() != 1 {
		t.Fatalf("after reset: %q, %d reads", p.Texts(), reads.Load())
	}
}

func TestQuickPanelSelectionFollowsFastSwitches(t *testing.T) {
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	panel := ui.NewTester(func() { (&host{}).panelView("dark", 100) }, 440, 560)
	defer panel.Close()
	background := func(key string) color.RGBA {
		t.Helper()
		tab, ok := panel.AccessNamed(word(key))
		if !ok {
			t.Fatal(key)
		}
		return panel.Image().RGBAAt(int(tab.Bounds.X+tab.Bounds.W)-14, int(tab.Bounds.Center().Y))
	}
	selected := background("Routing")
	clickPanel(t, panel, word("Usage"))
	panel.MoveTo(ui.Point{})
	crossed := false
	for range 6 {
		panel.Frame()
		if background("Allowances") == selected {
			crossed = true
			break
		}
	}
	if !crossed || !panel.Checked(word("Usage")) || !panel.HasText(word("7 days")) {
		t.Error("the content should switch immediately as the selection slides across")
	}
	clickPanel(t, panel, word("Routing"))
	panel.MoveTo(ui.Point{})
	panel.Advance(300 * time.Millisecond)
	if background("Routing") != selected || background("Usage") == selected {
		t.Error("reversing a switch left the selection behind")
	}
	panel.SetReduceMotion(true)
	clickPanel(t, panel, word("Usage"))
	if background("Usage") != selected || background("Routing") == selected {
		t.Error("Reduce Motion should move the selection immediately")
	}
}

func TestQuickPanelKeyboardNavigation(t *testing.T) {
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	p := ui.NewTester(func() { (&host{}).panelView("dark", 100) }, 440, 560)
	defer p.Close()
	if err := p.Focus(word("Routing")); err != nil {
		t.Fatal(err)
	}
	p.Key(0, ui.KeyRight)
	if !p.Checked(word("Allowances")) || !p.Focused(word("Allowances")) {
		t.Error("Right should select and focus Allowances")
	}
	p.Key(0, ui.KeyEnd)
	if !p.Checked(word("Usage")) || !p.HasText(word("30 days")) {
		t.Fatal("End should open Usage immediately")
	}
	if err := p.Focus(word("Today")); err != nil {
		t.Fatal(err)
	}
	p.Key(0, ui.KeyRight)
	if !p.Checked(word("7 days")) || !p.Checked(word("Usage")) {
		t.Error("Right on a period should change just that control")
	}
	p.Key(ui.Cmd, ui.Key1)
	if !p.Checked(word("Routing")) || p.HasText(word("7 days")) {
		t.Fatal("first tab shortcut left Usage visible")
	}
	p.Key(ui.Cmd, ui.Key3)
	if !p.Checked(word("7 days")) || !p.Checked(word("Usage")) {
		t.Fatal("returning to Usage lost its period")
	}
}

func TestQuickPanelReopensOnRouting(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/magpie/trace" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Has("wait") {
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, `{"object":"trace","seq":1,"routes":[{"id":1,"model":"reopen-test","provider":"relay","done":true,"status":200}]}`)
	}))
	t.Cleanup(peer.Close)
	t.Setenv("MAGPIE_ADDR", peer.Listener.Addr().String())
	h := &host{}
	open := func() *ui.Tester {
		return ui.NewTester(func() { h.panelView("light", 100) }, 440, 560)
	}
	for _, tab := range []string{"Allowances", "Usage", "Routing"} {
		t.Run(tab, func(t *testing.T) {
			p := open()
			defer p.Close()
			if !p.Checked(word("Routing")) || p.Checked(word("Allowances")) || p.Checked(word("Usage")) {
				t.Errorf("expected the Routing panel on reopen, saw %q", p.Texts())
			}
			waitForPanelText(t, p, "reopen-test")
			if !p.HasText(word("Open Routing")) {
				t.Errorf("missing link to Routing, saw %q", p.Texts())
			}
			clickPanel(t, p, word(tab))
			if !p.Checked(word(tab)) {
				t.Errorf("could not switch to %s", tab)
			}
		})
	}
}
