package gateway

import (
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

// joinPoolPrefix is text deltas past the stack's 1 KiB, so a write
// holding it is read where it is, joined to the tail only at its start.
var joinPoolPrefix = strings.Repeat("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello there, how are you today?\"}}\n\n", 24)

func TestJoinedWritesSeeAcrossTheCut(t *testing.T) {
	call := "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\": \"tool_use\",\"id\":\"toolu_1\",\"name\":\"Bash\",\"input\":{}}}\n\n"
	stop := "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, c := range []struct {
		name, stream string
		hEnds        bool
	}{
		{"call and stop", joinPoolPrefix + call + joinPoolPrefix + stop, true},
		{"text only", joinPoolPrefix + joinPoolPrefix, false},
	} {
		for cut := 1; cut < len(c.stream); cut++ {
			h := &holdWriter{}
			for _, w := range []string{c.stream[:cut], c.stream[cut:]} {
				h.see([]byte(w))
			}
			if h.ended != c.hEnds {
				t.Fatalf("%s cut at %d: ended %v, want %v", c.name, cut, h.ended, c.hEnds)
			}
		}
	}
}

// TestJoinedWritesAllocateNothing: a write larger than the stack's buffer
// is read with no allocation.
func TestJoinedWritesAllocateNothing(t *testing.T) {
	w := []byte(strings.Repeat(joinPoolPrefix, 2))
	if len(w) < 4<<10 {
		t.Fatalf("a %d-byte write: not past the stack", len(w))
	}
	h := &holdWriter{}
	h.see(w)
	if n := testing.AllocsPerRun(50, func() { h.see(w) }); n != 0 && !raceOn {
		t.Errorf("holdWriter: %.0f allocations a %d-byte write, want 0", n, len(w))
	}
}

// TestJoinedWritesApartAtOnce: replies read at once each see their own
// writes and their ends.
func TestJoinedWritesApartAtOnce(t *testing.T) {
	call := []byte(joinPoolPrefix + "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"tool_use\"}}\n\n" + joinPoolPrefix + "data: {\"type\":\"message_stop\"}\n\n")
	text := []byte(joinPoolPrefix + joinPoolPrefix + joinPoolPrefix)
	var wg sync.WaitGroup
	bad := make(chan string, 16)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 300 {
				w, want := text, false
				if g%2 == 0 {
					w, want = call, true
				}
				h := &holdWriter{}
				h.see(w)
				if h.ended != want {
					bad <- "a reply saw another's end, or missed its own"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(bad)
	for m := range bad {
		t.Fatal(m)
	}
}

func joinedScan(writes [][]byte) bool {
	var tail []byte
	for _, p := range writes {
		var b []byte
		if len(tail) == 0 {
			b = append(b, '\n')
		}
		b = append(append(b, tail...), p...)
		if streamEnded(b) {
			return true
		}
		tail = b[len(b)-min(len(b), holdTail):]
	}
	return false
}

func TestScanInPlaceSeesAsJoined(t *testing.T) {
	events := []string{
		joinPoolPrefix,
		"data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"short\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\": \"tool_use\",\"id\":\"toolu_1\"}}\n\n",
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"c\"}]},\"finish_reason\":null}]}\n\n",
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\": \"length\"}]}\n\n",
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n",
		"data: [DONE]\n\n", "data:[DONE]\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		"data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\"}}\n\n",
		"data: {\"type\": \"response.completed\"}\n\n",
		"data: {\"type\":\"response.incomplete\"}\n\n",
		"data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n",
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\" : {\"name\":\"f\"}}]},\"finishReason\":\"MAX_TOKENS\"}]}\n\n",
		"data: {\"error\":null,\"stop_reason\":\"max_tokens\"}\n\n",
		"data: {\"item\":{\"type\":\"tool_search_call\",\"execution\":\"client\"}}\n\n",
		"data: {\"delta\":{\"text\":\"says \\\"tool_use\\\" and \\\"type\\\":\\\"message_stop\\\" in text\"}}\n\n",
	}
	rng := rand.New(rand.NewPCG(11, 13))
	seen := map[bool]int{}
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(12) + 1 {
			e := events[rng.IntN(len(events))]
			if rng.IntN(3) == 0 {
				e = events[0] // mostly text, as a reply is
			}
			b.WriteString(e)
		}
		stream := b.String()
		var writes [][]byte
		for i := 0; i < len(stream); {
			n := []int{1, 30, 70, 900, 1000, 1100, 3000, 1 << 20}[rng.IntN(8)]
			n = min(rng.IntN(n)+1, len(stream)-i)
			writes = append(writes, []byte(stream[i:i+n]))
			i += n
		}
		want := joinedScan(writes)
		h := &holdWriter{}
		for _, w := range writes {
			h.see(w)
		}
		if h.ended != want {
			t.Fatalf("%q in %d writes: ended %v, want %v", stream, len(writes), h.ended, want)
		}
		seen[want]++
	}
	if seen[true] == 0 || seen[false] == 0 {
		t.Fatalf("missing stream ending cases: %v", seen)
	}
}
