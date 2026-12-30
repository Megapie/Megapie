package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestClientIPKeptHereNotShared(t *testing.T) {
	reportedHome(t)
	now := time.Now().Add(-time.Hour)
	Append(Record{Time: now, Agent: "claude", Provider: "anthropic", Model: "claude-opus-5-5", Input: 1000, Output: 100, Status: 200, ClientIP: "192.168.1.9", ClientFwd: "203.0.113.5"})

	page := QueryPage(All, Filter{}, 0, 50)
	if len(page.Rows) != 1 || page.Rows[0].ClientIP != "192.168.1.9" || page.Rows[0].ClientFwd != "203.0.113.5" {
		t.Fatalf("the ledger's row: %+v", page.Rows)
	}
	days, fault := RemoteDays(now, now, 1)
	if fault != nil || len(days.Days) != 1 || len(days.Days[0].Calls) != 1 {
		t.Fatalf("expected one remote call, got %+v, fault %v", days, fault)
	}
	b, err := json.Marshal(days)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "192.168.1.9") || strings.Contains(string(b), "203.0.113.5") {
		t.Fatalf("a remote call has the address: %s", b)
	}
}
