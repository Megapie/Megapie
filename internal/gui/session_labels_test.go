package gui

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/usage"
	"github.com/yetone/magpie/internal/usageapi"
)

// Another computer's request names its session by the title that computer
// shares; its own requests, and one of a computer that shares none, don't.
func TestSharedTitlesOnRequests(t *testing.T) {
	sandboxHome(t)
	const that, other = "0123456789abcdef", "fedcba9876543210"
	if err := usage.KeepSharedTitles(usage.SharedTitles{Computer: that, Titles: map[string]string{"claude:s": "tidy up"}}); err != nil {
		t.Fatal(err)
	}
	row := func(computer, session string) usageapi.Row {
		return usageapi.Row{Row: usage.Row{Record: usage.Record{Agent: "claude", Session: session, Computer: computer}}}
	}
	l := usageapi.Ledger{Rows: []usageapi.Row{row(that, "s"), row(that, "t"), row(that, ""), row("", "s"), row(other, "s")}}
	titleRequests(&l)
	var got []string
	for _, r := range l.Rows {
		got = append(got, r.Title)
	}
	if !slices.Equal(got, []string{"tidy up", "", "", "", ""}) {
		t.Fatalf("%q", got)
	}
}
