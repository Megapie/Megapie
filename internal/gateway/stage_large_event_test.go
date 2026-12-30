package gateway

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// eventEndEach is eventEnd as it was, a byte at a time.
func eventEndEach(b []byte) int {
	for i := 0; i+1 < len(b); i++ {
		if b[i] != '\n' {
			continue
		}
		if b[i+1] == '\n' {
			return i + 2
		}
		if b[i+1] == '\r' && i+2 < len(b) && b[i+2] == '\n' {
			return i + 3
		}
	}
	return -1
}

// Every string of up to eight of the bytes an event's end is made of, cut
// anywhere: the end is where it was, and looking on after the first part
// finds what looking through it all does.
func TestEventEndFromWhereItWas(t *testing.T) {
	const of = "a\r\n"
	n := 1
	for size := 0; size <= 8; size++ {
		for k := range n {
			b := make([]byte, size)
			for i, v := 0, k; i < size; i, v = i+1, v/len(of) {
				b[i] = of[v%len(of)]
			}
			want := eventEndEach(b)
			if got := eventEnd(b); got != want {
				t.Fatalf("eventEnd(%q) = %d, want %d", b, got, want)
			}
			for cut := range size {
				if eventEndEach(b[:cut]) >= 0 {
					break
				}
				if got := eventEndFrom(b, eventUnended(b[:cut])); got != want {
					t.Fatalf("%q after %q: %d, want %d", b, b[:cut], got, want)
				}
			}
		}
		n *= len(of)
	}
}

// holdingStage is a reader of a relayed stream that holds the event or
// line it is in the middle of: write is given the next of the stream, and
// held is what the reader has kept, its own bytes.
type holdingStage struct {
	write func(b []byte)
	held  func() []byte
}

func holdingStages() map[string]func() holdingStage {
	type stage interface{ write(b []byte) []byte }
	plain := func(s stage, buf *[]byte) holdingStage {
		return holdingStage{func(b []byte) { s.write(b) }, func() []byte { return *buf }}
	}
	kept := func(s stage, buf *stageBuf) holdingStage {
		return holdingStage{func(b []byte) { s.write(b) }, func() []byte { return buf.b[buf.gone:] }}
	}
	names := map[string]bool{"get_weather": true}
	return map[string]func() holdingStage{
		"ids": func() holdingStage { s := &idTidy{}; return kept(s, &s.buf) },
		"phases": func() holdingStage {
			s := &phaseTidy{}
			return kept(s, &s.buf)
		},
		"enum": func() holdingStage { s := &responsesEnumTidy{}; return kept(s, &s.buf) },
		"tool ids": func() holdingStage {
			s := &toolUseIDs{}
			return kept(s, &s.buf)
		},
		"calls in text, Messages": func() holdingStage {
			s := &anthropicTextCalls{names: names}
			return kept(s, &s.buf)
		},
		"calls in text, Responses": func() holdingStage {
			s := &responsesTextCalls{names: names, seq: -1}
			return kept(s, &s.buf)
		},
		"calls in text, Gemini": func() holdingStage {
			s := &geminiTextCalls{names: names}
			return kept(s, &s.buf)
		},
		"calls in text, Chat": func() holdingStage {
			s := &textCallTidy{names: names}
			return kept(s, &s.buf)
		},
		"reasoning": func() holdingStage {
			s := &reasoningTidy{}
			return kept(s, &s.buf)
		},
		"whole numbers": func() holdingStage {
			s := &argTidy{integers: true, proto: provider.Responses}
			return kept(s, &s.buf)
		},
		"thinking signatures": func() holdingStage {
			s := &sigFieldTidy{}
			return kept(s, &s.buf)
		},
		"carriage returns": func() holdingStage {
			s := &argTidy{stitched: true, integers: true, proto: provider.Responses}
			return kept(s, &s.buf)
		},
		"chat": func() holdingStage { s := &chatTidy{}; return kept(s, &s.buf) },
		"signatures": func() holdingStage {
			s := &sigTidy{by: "p"}
			return kept(s, &s.buf)
		},
		"signatures noted": func() holdingStage {
			s := &sigTidy{by: "p", native: true}
			return kept(s, &s.buf)
		},
		"namespaces":  func() holdingStage { s := &nsTidy{}; return kept(s, &s.buf) },
		"tool search": func() holdingStage { s := &searchTidy{}; return kept(s, &s.buf) },
		"prompt count": func() holdingStage {
			s := &startFill{estimate: func() int { return 1 }}
			return plain(s, &s.buf)
		},
		"free objects": func() holdingStage {
			s := &freeTidy{proto: provider.Responses}
			return kept(s, &s.buf)
		},
		"the hold": func() holdingStage {
			s := newHoldWriter(httptest.NewRecorder(), true)
			s.header.Set("Content-Type", "text/event-stream")
			s.wantWhole = true
			return holdingStage{func(b []byte) { s.Write(b) }, func() []byte { return s.held.Bytes()[s.scanned:] }}
		},
	}
}

// What a reader holds of an event was looked through when it came: with an
// end written into those bytes since, the next write must not find it, as
// one that looks from the start again does. That was 9 GB of looking in
// each stage for an event of 24 MB, which comes in some 750 reads.
func TestHeldEventIsLookedThroughOnce(t *testing.T) {
	first := `data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"delta":"` + strings.Repeat("a", 100)
	second := strings.Repeat("b", 100)
	for name, make := range holdingStages() {
		t.Run(name, func(t *testing.T) {
			s := make()
			s.write([]byte(first))
			held := s.held()
			if string(held) != first {
				t.Fatalf("holds %q", held)
			}
			at := len(first) - 50
			copy(held[at:], "\n\n")
			s.write([]byte(second))
			want := first[:at] + "\n\n" + first[at+2:] + second
			if got := s.held(); string(got) != want {
				t.Fatalf("looked through what it held again: %d bytes left of %d", len(got), len(want))
			}
			// and the end that comes is found, and that of a small event
			// behind it in the same read
			copy(s.held()[at:], "aa")
			s.write([]byte("\"}\n"))
			s.write([]byte("\n" + `data: {"type":"response.in_progress"}` + "\n\n"))
			if got := s.held(); len(got) > 0 {
				t.Fatalf("still holds %d bytes, of events that ended", len(got))
			}
		})
	}
}

// A Responses reply with one event of 24 MB, as a picture's is, through
// two stages that hold it, in reads of 32 KB.
func BenchmarkStagesLargeEvent(b *testing.B) {
	ev := []byte(fmt.Sprintf("event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"id\":\"ig_1\",\"type\":\"image_generation_call\",\"status\":\"completed\",\"result\":%q}}\n\n",
		strings.Repeat("iVBORw0KGgoAAAAN", 24<<20/16)))
	b.SetBytes(int64(len(ev)))
	b.ReportAllocs()
	for b.Loop() {
		made, ids := &reasoningTidy{}, &idTidy{}
		n := 0
		for p := range slices.Chunk(ev, 32<<10) {
			n += len(ids.write(made.write(p)))
		}
		n += len(ids.write(made.flush())) + len(ids.flush())
		made.buf.free()
		ids.buf.free()
		if n != len(ev) {
			b.Fatalf("%d bytes came out of %d", n, len(ev))
		}
	}
}

func TestRelayForwardsWholeEventsWithoutCopies(t *testing.T) {
	in := []byte(stageStream(10000, false))
	n := allocBytes(func() {
		s := newAnthropicStages()
		defer s.free()
		if out := s.write(in); !bytes.Equal(out, in) || len(s.flush()) != 0 {
			t.Fatal("a complete stream was changed or held back")
		}
	})
	if n > uint64(len(in))/4 {
		t.Fatalf("relaying %d unchanged bytes allocated %d", len(in), n)
	}
}

func TestRelayKeepsOnlyUnfinishedInput(t *testing.T) {
	in := strings.ReplaceAll(stageStream(14, false), "\n", "\r\n") + "data: partial"
	for _, step := range []int{1, 7, 128, 512, len(in)} {
		s := newAnthropicStages()
		var out bytes.Buffer
		scratch := make([]byte, step)
		for rest := in; len(rest) > 0; {
			n := copy(scratch, rest)
			rest = rest[n:]
			out.Write(s.write(scratch[:n]))
			clear(scratch)
		}
		out.Write(s.flush())
		s.free()
		if got := out.String(); got != in {
			t.Fatalf("reused %d-byte input changed stream at byte %d", step, firstDiff(in, got))
		}
	}
}

func largeImageEvent(size int) []byte {
	return []byte("event: response.output_item.done\ndata: " + `{"type":"response.output_item.done","output_index":0,"item":{"id":"ig_1","type":"image_generation_call","status":"completed","result":"` + strings.Repeat("iVBORw0KGgoAAAAN", size/16) + `"}}` + "\n\n")
}

func TestPhaseLeavesLargeItemsInPlace(t *testing.T) {
	done := largeImageEvent(1 << 20)
	item := topGet(eventData(done), "item").Raw
	whole := `{"object":"response","status":"completed","output":[` + item + `]}`
	for name, ev := range map[string][]byte{
		"done":      done,
		"added":     bytes.ReplaceAll(done, []byte("output_item.done"), []byte("output_item.added")),
		"completed": []byte("data: " + `{"type":"response.completed","response":` + whole + "}\n\n"),
		"whole":     []byte(whole),
	} {
		t.Run(name, func(t *testing.T) {
			n := allocBytes(func() {
				if name == "whole" {
					if !sameBytes((&phaseTidy{}).whole(ev), ev) {
						t.Fatal("changed image reply")
					}
					return
				}
				p := phaseTidy{}
				if !bytes.Equal(p.event(ev), ev) {
					t.Fatal("changed image event")
				}
			})
			if n > uint64(len(ev))/4 {
				t.Fatalf("checking phase of %d bytes allocated %d", len(ev), n)
			}
		})
	}
}

func TestRelayLargeSplitEvent(t *testing.T) {
	ev := largeImageEvent(3 << 20)
	n := allocBytes(func() {
		made, ids, phases := &reasoningTidy{}, &idTidy{}, &phaseTidy{}
		stages := relayStages{made, ids, phases}
		defer made.buf.free()
		defer ids.buf.free()
		defer phases.buf.free()
		at := 0
		check := func(b []byte) (int, error) {
			if len(b) > len(ev)-at || !bytes.Equal(ev[at:at+len(b)], b) {
				t.Fatalf("image changed at byte %d", at)
			}
			at += len(b)
			return len(b), nil
		}
		for part := range slices.Chunk(ev, 32<<10) {
			check(stages.write(part))
		}
		if err := stages.flush(check); err != nil || at != len(ev) {
			t.Fatalf("got %d/%d bytes: %v", at, len(ev), err)
		}
	})
	if n > 5*uint64(len(ev)) {
		t.Fatalf("relaying %d bytes in 32 KiB reads allocated %d", len(ev), n)
	}
}

func BenchmarkRelayLargeItem(b *testing.B) {
	ev := largeImageEvent(1 << 20)
	for _, step := range []int{32 << 10, len(ev)} {
		b.Run(fmt.Sprint(step), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(ev)))
			for b.Loop() {
				made, ids, p := &reasoningTidy{}, &idTidy{}, &phaseTidy{}
				stages := relayStages{made, ids, p}
				n := 0
				for part := range slices.Chunk(ev, step) {
					n += len(stages.write(part))
				}
				if err := stages.flush(func(part []byte) (int, error) { n += len(part); return len(part), nil }); err != nil || n != len(ev) {
					b.Fatalf("got %d/%d bytes: %v", n, len(ev), err)
				}
				made.buf.free()
				ids.buf.free()
				p.buf.free()
			}
		})
	}
}

func TestRelayWholeImageReply(t *testing.T) {
	fresh(t)
	item := topGet(eventData(largeImageEvent(3<<20)), "item").Raw
	reply := []byte(`{"id":"resp_1","object":"response","status":"completed","reasoning":{"effort":"medium"},"output":[` + item + `],"usage":{"input_tokens":42,"output_tokens":7}}`)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"pic"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	n := allocBytes(func() {
		rec := codexPostTo(s, `{"model":"relay/pic","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`)
		if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), reply) {
			t.Fatalf("whole image: %d, got %d bytes, want %d; prefix %.100s", rec.Code, rec.Body.Len(), len(reply), rec.Body.Bytes())
		}
	})
	calls := s.Recent()
	if len(calls) == 0 || calls[0].Usage.Input != 42 || calls[0].Usage.Output != 7 {
		t.Fatalf("expected 42 input and 7 output tokens for the image reply (%d calls)", len(calls))
	}
	t.Logf("whole %d bytes through HTTP allocated %d", len(reply), n)
	if n > 10*uint64(len(reply)) {
		t.Fatalf("whole %d-byte reply allocated %d", len(reply), n)
	}
}

func TestRelayUnchangedToolStream(t *testing.T) {
	in := []byte(strings.Repeat(": keep-alive\r\n\r\n", 8192) + "data: [DONE]\r\n\r\n")
	for name, stage := range map[string]relayStage{
		"namespaces": &nsTidy{}, "search": &searchTidy{},
		"Gemini": &geminiTextCalls{}, "objects": &freeTidy{proto: provider.Chat},
	} {
		t.Run(name, func(t *testing.T) {
			n := allocBytes(func() {
				if out := stage.write(in); !bytes.Equal(out, in) || len(stage.flush()) != 0 {
					t.Fatalf("got %d bytes, want unchanged stream of %d", len(out), len(in))
				}
			})
			if n > uint64(len(in))/4 {
				t.Fatalf("relaying %d unchanged bytes allocated %d", len(in), n)
			}
		})
	}
}

func TestRelayPhasesBesideAnImage(t *testing.T) {
	item := topGet(eventData(largeImageEvent(1<<20)), "item").Raw
	before := `{"type":"message","content":[{"type":"output_text","text":"Drawing"}]}`
	after := `{"type":"message","content":[{"type":"output_text","text":"Done"}]}`
	whole := `{"object":"response","status":"completed","output":[` + before + "," + item + "," + after + `]}`
	for name, b := range map[string][]byte{
		"whole":  []byte(whole),
		"stream": []byte("data: " + `{"type":"response.completed","response":` + whole + "}\n\n"),
	} {
		t.Run(name, func(t *testing.T) {
			var p phaseTidy
			var got []byte
			n := allocBytes(func() {
				if name == "whole" {
					got = p.whole(b)
				} else {
					got = p.event(b)
				}
			})
			if name == "stream" {
				got = eventData(got)
				got = []byte(topView(got, "response").Raw)
			}
			out := topView(got, "output")
			if out.Get("0.phase").Str != "commentary" || out.Get("2.phase").Str != "final_answer" ||
				out.Get("0.content.0.annotations").Raw != "[]" || out.Get("2.content.0.annotations").Raw != "[]" ||
				out.Get("1").Raw != item {
				t.Fatalf("lost image or message metadata: %.180s", got)
			}
			if n > 3*uint64(len(b)) {
				t.Fatalf("editing messages beside a %d-byte image allocated %d", len(item), n)
			}
		})
	}
}
