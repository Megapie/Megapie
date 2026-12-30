package usage

import (
	"bufio"
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// Replace only the version in a valid file. Keep the checksum valid to
// distinguish a version mismatch from a damaged header.
func changeIndexVersion(t *testing.T, path, key, other string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h, rest, ok := cutDiskEntry(b)
	prefix := appendDiskString(nil, key)
	if !ok || !bytes.HasPrefix(h, prefix) {
		t.Fatalf("missing %q header", key)
	}
	var next bytes.Buffer
	w := bufio.NewWriter(&next)
	if err := writeDiskEntry(w, append(appendDiskString(nil, other), h[len(prefix):]...)); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	next.Write(rest)
	// A previous read may still hold a read-only mapping of the old file.
	if err := os.WriteFile(path+".new", next.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceLogFile(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

func TestDiskVersionsAreIndependent(t *testing.T) {
	pageHome(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c := &rowChunk{Source: sessions.CallSource{Path: "s", Key: "s", Agent: "codex", Modified: now}}
	c.add(Row{Record: Record{Agent: "codex", Time: now, Model: "m", Input: 12}, Source: "log"}, "", 1, false)
	if err := toDisk("root", "meta", map[string]*rowChunk{"s": c}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restartLog)
	logLines(t, 0, 2*logBlockRows+300)
	restartLog()
	s := readLogSnapshot()
	if s.full.n != 2 {
		t.Fatalf("made %d blocks, want 2", s.full.n)
	}
	check := func(requests, log bool) {
		t.Helper()
		var rows int
		readDiskEntries(requestDiskPath(), "root", "meta", func(raw []byte, _ *diskMapping) bool {
			got, err := openDiskChunk(raw).read()
			if err != nil {
				t.Fatal(err)
			}
			if ch := got.unpack(); ch == nil || len(ch.Rows) != 1 || ch.row(0).Input != 12 {
				t.Fatal("lost input tokens")
			}
			rows++
			return true
		})
		if (rows == 1) != requests || rows > 1 {
			t.Errorf("kept %d request chunks, want valid=%v", rows, requests)
		}
		if rowsOfOtherVersion() == requests {
			t.Errorf("price check disagrees with request index validity %v", requests)
		}
		d := logDiskRead(s.path, s.off)
		if (d != nil) != log || (d != nil && d.full.n != 2) {
			t.Errorf("log blocks usable=%v, want %v", d != nil, log)
		}
	}
	check(true, true)
	for _, part := range []string{requestRowsVersion, sessions.CallCacheVersion()} {
		old := strings.Replace(requestDiskKey, part, "old", 1)
		changeIndexVersion(t, requestDiskPath(), requestDiskKey, old)
		check(false, true)
		changeIndexVersion(t, requestDiskPath(), old, requestDiskKey)
	}
	old := strings.Replace(logDiskKey, logRowsVersion, "old", 1)
	changeIndexVersion(t, logDiskPath(), logDiskKey, old)
	check(true, false)
	changeIndexVersion(t, logDiskPath(), old, logDiskKey)
	check(true, true)

	changeIndexVersion(t, logDiskPath(), logDiskKey, strings.Replace(logDiskKey, packedRowsVersion, "old", 1))
	changeIndexVersion(t, requestDiskPath(), requestDiskKey, strings.Replace(requestDiskKey, packedRowsVersion, "old", 1))
	check(false, false)
}
