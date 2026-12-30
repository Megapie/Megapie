//go:build !nogui

package tray

import (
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
			panel := ui.NewTester(func() { h.panelView("", tc.theme, tc.zoom) }, 440*scale, 560*scale)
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
	panel := ui.NewTester(func() { (&host{}).panelView("", "light", 100) }, 440, 560)
	defer panel.Close()
	waitForRequest(t, panel, "model-2")
}

func waitForRequest(t *testing.T, panel *ui.Tester, model string) {
	t.Helper()
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		panel.Frame()
		if panel.HasText(model) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("missing %s in %v", model, panel.Texts())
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
	panel := ui.NewTester(func() { (&host{}).panelView("", "light", 100) }, 440, 560)
	defer panel.Close()
	waitForRequest(t, panel, "recent-1")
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
	waitForRequest(t, panel, "recent-2")
}
