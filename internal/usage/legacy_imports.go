package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Earlier versions imported calls from CC Switch and plugins into the log.
// Their local indexes still identify duplicates in session files and shared days.
type importHistory struct {
	held   *ccsHeld
	served map[string]int64
}

var legacyImports = sync.OnceValue(func() importHistory {
	return readImportHistory(filepath.Dir(Path()))
})

func readImportHistory(dir string) importHistory {
	read := func(name string, data any) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			return
		}
		if err == nil {
			err = json.Unmarshal(b, data)
		}
		if err != nil {
			log.Printf("reading usage history %s: %v", name, err)
		}
	}
	var cc struct {
		Held []string `json:"held"`
	}
	var history importHistory
	read("cc-switch-usage.json", &cc)
	read("plugin-served.json", &history.served)
	history.held = heldCalls(cc.Held)
	return history
}

// ccsHeld are the session files' calls held back, by ccsHeldKey, and a sum
// of them for the caches built on what hides leaves out (readCleared).
type ccsHeld struct {
	keys map[string]bool
	sum  string
}

// ccsHeldKey is a session file's call by what every row made of it keeps
// (logRecord, and rowChunk's packed rows, which keep no message id): its
// time to the nanosecond, session, request, input and output.
func ccsHeldKey(at time.Time, session, rid string, in, out int) string {
	return strconv.FormatInt(at.UnixNano(), 36) + "\x00" + session + "\x00" + rid + "\x00" + strconv.Itoa(in) + "\x00" + strconv.Itoa(out)
}

// holds is whether r is a session file's call held back.
func (h *ccsHeld) holds(r *Record) bool {
	return h != nil && len(h.keys) > 0 && h.keys[ccsHeldKey(r.Time, r.Session, r.RequestID, r.Input, r.Output)]
}

func (h *ccsHeld) key() string {
	if h == nil {
		return ""
	}
	return h.sum
}

func heldCalls(keys []string) *ccsHeld {
	if len(keys) == 0 {
		return nil
	}
	h := &ccsHeld{keys: make(map[string]bool, len(keys))}
	for _, k := range keys {
		h.keys[k] = true
	}
	sorted := slices.Sorted(maps.Keys(h.keys))
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	h.sum = hex.EncodeToString(sum[:8])
	return h
}

// ownServed are the rids of plugin-served.json.
func ownServed() map[string]bool {
	out := map[string]bool{}
	for rid := range legacyImports().served {
		out[rid] = true
	}
	return out
}

// ServedDays are the rids of the calls a plugin listed as its own from the
// day of since on, by the day they were made here, each day's sorted: what
// this computer's shared days say it served (SharedDay.Served).
func ServedDays(since time.Time) map[string][]string {
	m := legacyImports().served
	from := since.Format(time.DateOnly)
	out := map[string][]string{}
	for rid, at := range m {
		day := time.UnixMilli(at).Local().Format(time.DateOnly)
		if day >= from {
			out[day] = append(out[day], rid)
		}
	}
	for _, rids := range out {
		slices.Sort(rids)
	}
	return out
}
