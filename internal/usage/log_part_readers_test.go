package usage

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentReadersAcrossLogParts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	if err := os.MkdirAll(logArchiveDir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	add := func(n int, data string) {
		t.Helper()
		if err := os.WriteFile(logPartPath(path, logPartName(n, false)), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want string) {
		t.Helper()
		stream, err := statLogStream(path)
		if err != nil {
			t.Error(err)
			return
		}
		h, err := stream.hashTo(stream.size())
		if err != nil {
			t.Error(err)
			return
		}
		sum := sha256.Sum256([]byte(want))
		if !bytes.Equal(h.Sum(nil), sum[:]) {
			t.Errorf("log differs from %q", want)
		}
	}
	add(1, "first\n")
	read("first\n")
	add(2, "second\n")
	var readers sync.WaitGroup
	for range 2 {
		readers.Go(func() { read("first\nsecond\n") })
	}
	readers.Wait()
}
