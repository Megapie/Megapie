package usage

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/klauspost/compress/s2"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settings"
)

// Pin the bytes shared by both indexes before compression. A different
// valid S2 encoding of those bytes does not invalidate a stored block.
func TestPackedRowsAsVersioned(t *testing.T) {
	at := time.Date(2026, 9, 30, 12, 0, 0, 123, time.UTC)
	c := &rowChunk{Source: sessions.CallSource{Path: "calls", Key: "key", Agent: "codex", Size: 987, Modified: at}}
	credits, compacted := 1.25, true
	c.add(Row{Record: Record{
		Agent: "codex", Provider: "openai", Time: at, Status: 200, Model: "m", Served: "v",
		Session: "s", ResponseID: "resp", RequestID: "req", Compaction: &compacted, Credits: &credits,
		Input: 11, Output: 12, Reasoning: 3, CacheRead: 17, CacheWrite: 19, CacheWrite1h: 5,
		TTFT: 170, Millis: 1310, UpBytes: 3500, DownBytes: 764, RouteID: 52, Tries: 2,
	}, Cost: 0.25, Priced: true, codexActor: "child"}, "msg", 37, false)
	c.add(Row{Record: Record{
		Agent: "claude", Time: at.Add(time.Second), Status: 429, Error: "rate limited", Rejected: true,
	}, Source: "log"}, "", 42, true)
	raw, err := openDiskChunk(diskEntry(nil, c)).read()
	if err != nil {
		t.Fatal(err)
	}
	if got := raw.unpack(); got == nil || len(got.Rows) != 2 || got.row(0).CacheWrite1h != 5 || got.codexActors.at(0) != "child" || !got.row(1).Rejected {
		t.Fatal("incomplete disk round trip")
	}
	raw.Source = c.Source
	raw.Archive, err = s2.Decode(nil, raw.Archive)
	if err != nil {
		t.Fatal(err)
	}
	checkDiskVersion(t, packedRowsVersion, diskEntry(nil, raw),
		"rows-v1 805e6fcc6b8d29f127ffaaa14de06878460ddcaf96851fc69b6a526f6af9c3fb")
}

// Exercise the row builder and its account and pricing lookups independently
// of the file layout. The call parser has its own version in sessions.
func TestRequestRowsAsVersioned(t *testing.T) {
	pageHome(t)
	at := time.Date(2026, 9, 30, 12, 0, 0, 123, time.UTC)
	cs := []sessions.Call{
		{
			Agent: "codex", Time: at, Model: "m", Session: "user", ResponseID: "resp",
			ThreadID: "child", Compaction: true, AccountID: "ws", UserID: "member",
			Upstream: "openai", Effort: "high", Tokens: sessions.Tokens{Input: 300, Output: 17, CacheRead: 32},
		},
		{Agent: "claude", Time: at, Requested: "m[1m]", Model: "served", RequestID: "req", Error: "rate_limit"},
	}
	ids := sessionAccounts{{"ws", "member"}: {"me", true}}
	c := sessionChunk(sessions.CallSource{}, cs, newRowPricer(settings.Load()), ids).unpack()
	if c == nil || len(c.Rows) != 2 {
		t.Fatal("missing calls")
	}
	first := c.row(0)
	if !first.Priced || first.Cost <= 0 || first.SessionAccount != "me" || c.codexActors.at(0) != "child" {
		t.Fatalf("unpriced or unattributed call: %+v", first)
	}
	b, err := json.Marshal([]Row{first, c.row(1)})
	if err != nil {
		t.Fatal(err)
	}
	checkDiskVersion(t, requestRowsVersion, b,
		"magpie-requests-v2 d7ea99a65aba6c785a4770f06dde39a63dc486a8b34b5662e360042d2e7d918c")
}

func TestGatewayRowsAsVersioned(t *testing.T) {
	pageHome(t)
	t.Cleanup(restartLog)
	logLines(t, 0, 2*logBlockRows+300)
	restartLog()
	s := readLogSnapshot()
	if s.full.n != 2 {
		t.Fatalf("got %d log blocks", s.full.n)
	}
	b, err := json.Marshal(logRead(t, s))
	if err != nil {
		t.Fatal(err)
	}
	checkDiskVersion(t, logRowsVersion, b,
		"magpie-log-v4 2a6d88c3438251e5c4b3092a99e41c43dd193df98ef2c43af12cd7746b7bc2bb")
}

func checkDiskVersion(t *testing.T, version string, b []byte, want string) {
	t.Helper()
	if got := fmt.Sprintf("%s %x", version, sha256.Sum256(b)); got != want {
		t.Fatalf("got %s, want %s. Check the stored data and raise its version if old rows are incompatible.", got, want)
	}
}
