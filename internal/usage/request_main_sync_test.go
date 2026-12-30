package usage

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

func TestRequestPageUpstreamNamesAndRemoteRouting(t *testing.T) {
	pageHome(t)
	now := time.Now()
	calls := []struct{ wire, served string }{
		{"", "vendor-model"}, {"vendor-model", "vendor-model"},
		{"group/auto", "vendor-model"}, {"group/auto", "alias"},
	}
	for i := range 90 {
		call := calls[i%len(calls)]
		Append(Record{Time: now.Add(time.Duration(i) * time.Second), Agent: "codex", Via: "magpie", Provider: "relay",
			Model: "alias", Wire: call.wire, Served: call.served, Input: 10, Output: 1, Status: 200})
	}
	for _, current := range []string{"", "vendor-model", "group/auto", ""} {
		if err := settings.Save(settings.Settings{ModelIDs: map[string]string{"relay/alias": current}}); err != nil {
			t.Fatal(err)
		}
		for repeat := 0; repeat < 2; repeat++ {
			page := QueryPage(All, Filter{}, 0, 100)
			ledger := LedgerOf(All, Filter{})
			for _, rows := range [][]Row{page.Rows, ledger.Rows} {
				if len(rows) != 90 {
					t.Fatalf("rows = %d", len(rows))
				}
				for i, row := range rows {
					wire := calls[(len(rows)-1-i)%len(calls)].wire
					if row.Wire != wire || row.Swapped != (wire == "") || row.Routed != (wire == "group/auto") || row.Via != "magpie" {
						t.Fatalf("current %q, sent %q: got wire %q, swapped %v, routed %v, via %q", current, wire, row.Wire, row.Swapped, row.Routed, row.Via)
					}
				}
			}
		}
	}
}
