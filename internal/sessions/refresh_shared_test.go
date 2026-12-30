package sessions

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A file never read before has no parse to serve: a page waits for the
// read already under way, rather than reading it a second time.
func TestReadWaitsForAFirstReadUnderWay(t *testing.T) {
	inZone(t, 0)
	claude, _ := setup(t)
	moreSessions(t, claude, 12)

	hold, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var parsed atomic.Int32
	parseHook = func() {
		parsed.Add(1)
		once.Do(func() { close(started) })
		<-hold
	}
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(func() { release(); parseHook = nil })

	warm := make(chan struct{})
	go func() { defer close(warm); statsAt(0, statsNow) }()
	select {
	case <-started:
	case <-warm:
		t.Fatal("the warm-up parsed none of the new files")
	}
	before := parsed.Load()

	listed := make(chan []Session, 1)
	go func() { listed <- List(0) }()
	select {
	case <-listed:
		t.Fatal("List answered without the files being read")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	var got []Session
	select {
	case got = <-listed:
	case <-time.After(30 * time.Second):
		t.Fatal("List never answered")
	}
	<-warm
	if len(got) < 12 {
		t.Fatalf("listed %d sessions", len(got))
	}
	total := before
	mu.Lock()
	n := len(cache)
	mu.Unlock()
	if p := parsed.Load(); p != int32(n) {
		t.Fatalf("%d files read %d times (%d before the page asked)", n, p, total)
	}
}

// The stores two reads share stay open until the last of them is done: a
// read that ends first must not close what the other still reads.
func TestStoresLiveAsLongAsTheirLastUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	first := useDBs()
	db := openDB(path)
	second := useDBs()
	if openDB(path) != db {
		mu.Unlock()
		t.Fatal("a second read opened its own handle")
	}
	second()
	mu.Unlock()
	if db == nil {
		t.Fatal("not opened")
	}
	if err := db.Ping(); err != nil {
		t.Fatalf("closed while a read still used it: %v", err)
	}
	mu.Lock()
	first()
	open := dbs[path] != nil
	mu.Unlock()
	if open || db.Ping() == nil {
		t.Fatal("left open after the last read")
	}
}

// A path listed twice in one read is read once. Each listing was a job of
// its own on one parsing entry, so the second publish closed a nil
// channel and took magpie down a few seconds after every start (#2932).
func TestRefreshReadsAPathListedTwiceOnce(t *testing.T) {
	inZone(t, 0)
	claude, _ := setup(t)
	moreSessions(t, claude, 3)
	var parsed atomic.Int32
	parseHook = func() { parsed.Add(1) }
	t.Cleanup(func() { parseHook = nil })

	mu.Lock()
	defer mu.Unlock()
	loadCache()
	defer useDBs()()
	files := allFiles()
	if len(files) < 3 {
		t.Fatalf("listed %d files", len(files))
	}
	twice := append(append([]file(nil), files...), files[0], files[len(files)-1])
	refresh(twice, files)
	if n := int(parsed.Load()); n != len(files) {
		t.Fatalf("parsed %d times for %d files", n, len(files))
	}
	for _, f := range files {
		if cache[f.path] == nil {
			t.Fatalf("%s has no parse", f.path)
		}
		if parsing[f.path] != nil {
			t.Fatalf("%s is still being read", f.path)
		}
	}
}
