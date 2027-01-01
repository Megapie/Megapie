package gateway

import (
	"fmt"
	"strings"
	"testing"
)

// inPlaceStreams are replies of each protocol: ones that loop in their
// text, their reasoning or a call's arguments, and ones that don't.
func inPlaceStreams() map[string]string {
	var a, th, chat, resp, blank, fine strings.Builder
	a.WriteString("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"claude-x\"}}\n\n")
	th.WriteString(a.String())
	th.WriteString("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&a, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Now I will write the file.\\n\"}}\n\n")
		fmt.Fprintf(&th, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"Wait, let me check again. \"}}\n\n")
		fmt.Fprintf(&chat, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"再看一下这个文件。\"}}]}\n\n")
		fmt.Fprintf(&resp, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Same line again\\n\"}\n\n")
		fmt.Fprintf(&fine, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"word %d \"}}]}\n\n", i)
	}
	blank.WriteString("data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"js\",\"arguments\":\"{\\\"code\\\":\\\"x\"}}]}}]}\n\n")
	pad := strings.Repeat(`\\n`, 1000)
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&blank, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"%s\"}}]}}]}\n\n", pad)
	}
	fine.WriteString("data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	// an event that never ends, past what is held of one
	unended := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("x", firstMost+1000)
	return map[string]string{"unended": unended, "anthropic": a.String(), "thinking": th.String(), "chat": chat.String(),
		"responses": resp.String(), "blank": blank.String(), "fine": fine.String()}
}

// writeFrom gives w each step bytes of s from one buffer, written over
// with junk once w is done with it, as a writer's caller may.
func writeFrom(s string, step int, w func([]byte) bool) {
	buf := make([]byte, step)
	for i := 0; i < len(s); i += step {
		n := copy(buf, s[i:min(i+step, len(s))])
		stop := w(buf[:n])
		for j := range buf {
			buf[j] = '#'
		}
		if stop {
			return
		}
	}
}

// TestFirstTokenReadsWritesInPlace: what the first token's reader tells of
// a reply read where each write is, the write written over after it, is
// what it tells of the reply written whole.
func TestFirstTokenReadsWritesInPlace(t *testing.T) {
	facts := func(f *firstToken) string {
		return fmt.Sprintf("first %v text %v reasoning %v think %v hidden %v shown %d sum %d began %v off %v read %d pend %q",
			f.first > 0, f.text > 0, f.reasoning > 0, f.think > 0, f.hidden, f.shown, f.sum, f.began, f.off, f.read, f.pend)
	}
	for name, s := range inPlaceStreams() {
		var whole firstToken
		whole.see([]byte(s))
		for _, step := range []int{1, 5, 64, 333, 4096} {
			if len(s) > firstMost && step < 4096 {
				continue
			}
			var f firstToken
			writeFrom(s, step, func(b []byte) bool { f.see(b); return false })
			if got, want := facts(&f), facts(&whole); got != want {
				t.Errorf("%s, %d bytes a write:\n%s\nwant\n%s", name, step, got, want)
			}
		}
		if whole.sum == 0 && name != "unended" {
			t.Errorf("%s: no content counted", name)
		}
	}
}

// TestStreamReadersCopyNoWholeEvent: a write of whole events is read with
// no copy by the first token's reader.
func TestStreamReadersCopyNoWholeEvent(t *testing.T) {
	ev := []byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello there\"}}\n\n")
	var f firstToken
	f.see(ev) // its first text, marked
	i := 0
	n := testing.AllocsPerRun(50, func() {
		i++
		ev[len(ev)-20] = byte('a' + i%26) // not one unit over and over
		f.see(ev)
	})
	if n != 0 && !raceOn {
		t.Errorf("%.0f allocations a whole event, want 0", n)
	}
}
