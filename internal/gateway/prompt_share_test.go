package gateway

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// conversation is a request body of a conversation n turns long, each turn
// size bytes: the next request is this one with a turn more.
func grownConversation(n, size int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"system":"you help","messages":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"role":"user","content":"turn %d %s"}`, i, bytes.Repeat([]byte{'a' + byte(i%26)}, size))
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

// A conversation's requests share what they have alike, and each reads
// back as it was sent.
func TestKeptBodiesShareAConversation(t *testing.T) {
	fresh(t)
	allowRequestContent(t)
	var tr trace
	var sent [][]byte
	for id := int64(1); id <= 40; id++ {
		body := grownConversation(int(id)+2, 16<<10)
		sent = append(sent, bytes.Clone(body))
		tr.keepBody(id, provider.Anthropic, body)
	}
	shared := 0
	for _, b := range tr.bodies {
		if len(b.segs) > 1 {
			shared++
		}
		if len(b.segs) > shareSegs {
			t.Fatalf("body %d kept in %d pieces", b.id, len(b.segs))
		}
	}
	if shared < promptBodies-1 {
		t.Fatalf("%d of %d bodies share", shared, len(tr.bodies))
	}
	for id := int64(1); id <= 40; id++ {
		kb, done, ok := tr.keptBodyOf(id)
		done()
		if ok != (id > 40-promptBodies) {
			t.Fatalf("body %d kept %v", id, ok)
		}
		if ok && !bytes.Equal(kb.body, sent[id-1]) {
			t.Fatalf("body %d reads back changed", id)
		}
	}
}

// What doesn't share enough is kept whole: another conversation, a small
// body, and one that starts as a much longer one did (a summary).
func TestKeptBodiesShareOnlyMostOfOne(t *testing.T) {
	fresh(t)
	allowRequestContent(t)
	var tr trace
	long := grownConversation(40, 16<<10)
	tr.keepBody(1, provider.Anthropic, long)
	cases := map[int64][]byte{
		2: grownConversation(3, 16<<10),                                                            // starts as 1 does, a small part of it
		3: bytes.ReplaceAll(grownConversation(41, 16<<10), []byte("you help"), []byte("you test")), // differs early
		4: []byte(`{"system":"you help","messages":[]}`),
	}
	for id := int64(2); id <= 4; id++ {
		tr.keepBody(id, provider.Anthropic, cases[id])
	}
	for _, b := range tr.bodies {
		if len(b.segs) != 1 {
			t.Fatalf("body %d kept in %d pieces", b.id, len(b.segs))
		}
	}
	for id, want := range cases {
		if kb, done, ok := tr.keptBodyOf(id); !ok || !bytes.Equal(kb.body, want) {
			t.Fatalf("body %d: %v", id, ok)
		} else {
			done()
		}
	}
}
