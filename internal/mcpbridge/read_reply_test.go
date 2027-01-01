package mcpbridge

import (
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
)

// TestReadReply: an answer is read as far as it came, its length said or
// not, and one that isn't all there says so. One whose length is said is read
// into a buffer of it.
func TestReadReply(t *testing.T) {
	text := strings.Repeat("a picture, ", 200000)
	for _, c := range []struct {
		name  string
		said  int64
		body  string
		whole bool
	}{
		{"said", int64(len(text)), text, true},
		{"not said", -1, text, true},
		{"cut off", int64(len(text)) + 5000, text, false},
		{"none", 0, "", true},
		{"said, and nothing came", 5000, "", false},
		{"said to be 0", 0, text, true},
	} {
		got, err := readReply(&http.Response{ContentLength: c.said, Body: io.NopCloser(strings.NewReader(c.body))})
		if string(got) != c.body || (err == nil) != c.whole {
			t.Errorf("%s: %d bytes of %d, %v", c.name, len(got), len(c.body), err)
		}
	}
	// no buffer is set aside for a length nothing has
	got, _ := readReply(&http.Response{ContentLength: 1 << 50, Body: io.NopCloser(strings.NewReader("little"))})
	if string(got) != "little" {
		t.Errorf("%q", got)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	readReply(&http.Response{ContentLength: int64(len(text)), Body: io.NopCloser(strings.NewReader(text))})
	runtime.ReadMemStats(&after)
	if took := after.TotalAlloc - before.TotalAlloc; took > uint64(len(text))*3/2 {
		t.Errorf("%d KB set aside for %d KB", took>>10, len(text)>>10)
	}
}
