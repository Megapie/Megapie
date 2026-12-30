package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// TestSeenOfIsOfSessions: a row's look at what the gateway sent for its
// session is the list OfSession copies, and takes no memory.
func TestSeenOfIsOfSessions(t *testing.T) {
	pageHome(t)
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(Path())
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i, id := range []string{"a", "a", "copy", "old", "old"} {
		at := now
		if id == "old" {
			at = now.Add(-time.Duration(i) * 24 * time.Hour)
		}
		enc.Encode(Record{Time: at, Agent: "claude", Provider: fmt.Sprint("p", i), Model: "m", Session: id, Input: 10, Status: 200})
	}
	f.Close()
	rows := []sessions.Session{{Agent: "claude", ID: "a"}, {Agent: "claude", ID: "x", Copies: []string{"none", "copy"}}, {Agent: "claude", ID: "old"}, {Agent: "claude", ID: "none"}}
	for at, since := range []time.Time{{}, now.Add(-time.Minute), now.Add(-80 * time.Hour)} {
		x := Vias(since)
		for _, s := range rows {
			seen, own := x.SeenOf(&s), x.OfSession(s)
			if !reflect.DeepEqual(seen, own) {
				t.Fatalf("since %v, %s: seen %+v, of its own %+v", since, s.ID, seen, own)
			}
			// since the third, one of old's two calls is told
			if want := map[string][3]int{"a": {2, 2, 2}, "x": {1, 1, 1}, "old": {2, 0, 1}}[s.ID][at]; len(own) != want || want == 0 && own != nil {
				t.Fatalf("since %v, %s: %+v, want %d", since, s.ID, own, want)
			}
			if len(own) > 0 {
				own[0].Provider = "changed"
				if x.SeenOf(&s)[0].Provider == "changed" {
					t.Fatalf("%s: OfSession's list is the index's own", s.ID)
				}
			}
		}
	}
	x := Vias(time.Time{})
	if n := testing.AllocsPerRun(100, func() {
		for i := range rows {
			x.SeenOf(&rows[i])
		}
	}); n > 0 && !raceOn {
		t.Fatalf("four rows' looks took %v allocations", n)
	}
}
