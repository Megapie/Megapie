package usage

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A write a stop or a full disk cut short leaves the log's last line without
// its end. The calls after it are whole and count: 1,000, 3,000 and 4,000
// tokens around the lost one come to 8,000, whoever writes the next, and
// whether the gateway was started again since or has the log open still.
func TestCallsAfterACutLineCount(t *testing.T) {
	writers := map[string]func(t *testing.T, r Record){
		"a call":                 func(_ *testing.T, r Record) { Append(r) },
		"a call that tells more": func(_ *testing.T, r Record) { AppendWith(r, Extra{RequestType: RequestStream}) },
		"a call an app reported": func(t *testing.T, r Record) {
			if took, err := IngestReported([]Record{r}); err != nil || !took[0] {
				t.Fatal(took, err)
			}
		},
	}
	for name, write := range writers {
		for _, restarted := range []bool{true, false} {
			when := ", the gateway running"
			if restarted {
				when = ", the gateway started again"
			}
			t.Run(name+when, func(t *testing.T) {
				reportedHome(t)
				call := func(n int) Record {
					return Record{Time: time.Now(), RequestID: strings.Repeat("r", n), Agent: "app", Provider: "relay", Model: "m", Status: 200, Input: 1000 * n}
				}
				Append(call(1))
				if restarted {
					closeHeldLog()
				}
				f, err := os.OpenFile(Path(), os.O_APPEND|os.O_WRONLY, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString(`{"t":"2026-12-31T01:02:03Z","agent":"app","provider":"relay","model":"m","in":20`); err != nil {
					t.Fatal(err)
				}
				f.Close()
				write(t, call(3))
				Append(call(4))
				if sum := LedgerOf(All, Filter{}).Sum; sum.Input != 8000 || sum.Calls != 3 {
					t.Errorf("%d calls of %d tokens counted, want 3 of 8000", sum.Calls, sum.Input)
				}
			})
		}
	}
}

// A call that can't be written to the log is missing from every page: that
// is said once in magpie's own log, with the file and why, and once more
// with how many are missing when calls are written again.
func TestUnwrittenCallsAreSaid(t *testing.T) {
	reportedHome(t)
	var said bytes.Buffer
	out, flags := log.Writer(), log.Flags()
	log.SetOutput(&said)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(out); log.SetFlags(flags) })
	call := func() { Append(Record{Agent: "app", Provider: "relay", Model: "m", Status: 200, Input: 1000}) }
	call()
	if said.Len() != 0 {
		t.Fatalf("said of a call that was written: %s", &said)
	}
	// a folder in the log's place: a write to it fails on every system
	closeHeldLog()
	aside := Path() + ".aside"
	if err := os.Rename(Path(), aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(Path(), 0o755); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		call()
	}
	if got := said.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, filepath.Base(Path())) || !strings.Contains(got, "can't be written") {
		t.Errorf("three calls that couldn't be written, said: %q", got)
	}
	said.Reset()
	if err := os.Remove(Path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, Path()); err != nil {
		t.Fatal(err)
	}
	call()
	call()
	if got := said.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "missing from it: 3") {
		t.Errorf("written again after three calls were lost, said: %q", got)
	}
	if sum := LedgerOf(All, Filter{}).Sum; sum.Calls != 3 {
		t.Errorf("%d calls counted, want the 3 that were written", sum.Calls)
	}
}

// closeHeldLog is the end of the program, as far as the log it has open.
func closeHeldLog() {
	mu.Lock()
	defer mu.Unlock()
	if heldLog.f != nil {
		heldLog.f.Close()
		heldLog.f = nil
	}
}
