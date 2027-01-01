package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// What a cap counts of a call whose vendor didn't say what it used is on its
// row, through the log's blocks and a start that reads them kept
// (log-v1.bin): held in memory alone, a restart would give the cap back.
func TestEstimatesKeptThroughAStart(t *testing.T) {
	pageHome(t)
	settleLogClock(t)
	t.Cleanup(restartLog)
	loaded := 0
	logDiskLoaded = func(n int) { loaded = n }
	t.Cleanup(func() { logDiskLoaded = nil })
	restartLog()
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)
	var want []Record
	write := func(n int) {
		f, err := os.OpenFile(Path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		enc := json.NewEncoder(f)
		for range n {
			i := len(want)
			r := Record{Time: at.Add(time.Duration(i) * time.Minute), Agent: "codex", Provider: "relay", Model: "m", Session: fmt.Sprint("s", i/40), Input: i, Status: 200}
			if i%50 == 7 {
				r.Input, r.EstInput, r.EstCacheRead, r.EstOutput = 0, 1000+i, 20*i, 500+i
			}
			if err := enc.Encode(r); err != nil {
				t.Fatal(err)
			}
			want = append(want, r)
		}
	}
	check := func(when string) {
		t.Helper()
		var got []Record
		readLogSnapshot().visit(time.Time{}, func(r Record) {
			r.Time = r.Time.UTC()
			got = append(got, r)
		})
		if len(got) != len(want) {
			t.Fatalf("%s: %d rows of %d", when, len(got), len(want))
		}
		for i := range want {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("%s: row %d reads\n%+v\nwant\n%+v", when, i, got[i], want[i])
			}
		}
	}
	write(2*logBlockRows + 60)
	check("parsed")
	write(60) // goes on in the block the read before left open
	check("added to")
	restartLog()
	check("after a start")
	if loaded != 2 {
		t.Fatalf("the start read %d blocks from the file, want 2", loaded)
	}
}

// Caps and typed balances count a call its vendor said nothing of at what
// the gateway estimates; the pages' own prices stay the recorded tokens'.
// gpt-9 is $1 in and $2 out a million: 3M in and 1M out come to $5.
func TestCapsCountEstimates(t *testing.T) {
	spendHome(t)
	forgetProviderSpend()
	t.Cleanup(forgetProviderSpend)
	key := provider.KeyID("sk-a")
	now := time.Now()
	start := now.Add(-time.Hour)
	unsaid := Record{Time: now.Add(-time.Minute), Agent: "codex", Provider: "relay", Model: "gpt-9", ProviderKeyID: key,
		EstInput: 3e6, EstCacheRead: 7e6, EstOutput: 1e6, Status: 200}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-9 }
	check := func(when string, calls int, want float64) {
		t.Helper()
		if got := keyUSD(key, start); !near(got, want) {
			t.Errorf("%s: the key spent %v, want %v", when, got, want)
		}
		use, err := ProviderUsed("relay", start, time.Time{})
		if err != nil || !near(use.USD, want) || use.Calls != calls || use.Tokens(false) != int64(calls)*4e6 || use.Tokens(true) != int64(calls)*11e6 {
			t.Errorf("%s: the provider used %+v (%v), want $%v, %d calls of 4M tokens and 7M cache reads", when, use, err, want, calls)
		}
	}
	Append(unsaid)
	check("read", 1, 5)
	Append(unsaid)
	check("counted up", 2, 10)
	forgetProviderSpend()
	spendMemo.Lock()
	forgetSpend()
	spendMemo.Unlock()
	check("read again", 2, 10)
	spends, ok := KeySpends(key, start)
	if !ok || len(spends) != 2 || !near(spends[0].USD, 5) {
		t.Errorf("the balance's curve is drawn from %+v (%v), want two calls of $5", spends, ok)
	}
	if err := KeepShared(SharedDay{Computer: "a1b2c3d4", Name: "A", Day: unsaid.Time.Format(time.DateOnly), Calls: []SharedCall{{Record: unsaid}}}); err != nil {
		t.Fatal(err)
	}
	if got, ok := KeySpentShared(key, start); !ok || !near(got, 5) {
		t.Errorf("another computer's call spent %v (%v), want 5", got, ok)
	}
	if got, priced := NewCoster()(unsaid); got != 0 || !priced {
		t.Errorf("a page prices the call at $%v, want nothing: its vendor said nothing", got)
	}
}
