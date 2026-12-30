package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// memberStreamOf is a stream of n events, every fifth naming model m1,
// with text between and lines ended by eol.
func memberStreamOf(n int, eol string) string {
	var b strings.Builder
	for i := range n {
		if i%5 == 0 {
			fmt.Fprintf(&b, `data: {"type":"message_start","message":{"model":"m1","id":"msg_%d"}}`+"%s%s", i, eol, eol)
			continue
		}
		fmt.Fprintf(&b, "event: content_block_delta%sdata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"word %d of the reply\"}}%s%s", eol, i, eol, eol)
	}
	return b.String() + "data: [DO"
}

// TestMemberStreamNamedInPieces: a stream written to the namer in pieces
// of every size, the caller's buffer written over after each write, comes
// out as written whole, each event's model named; a write's whole lines
// go on from where they were written, and only the line it cuts is held.
func TestMemberStreamNamedInPieces(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		stream := memberStreamOf(60, eol)
		run := func(piece int) (string, int) {
			rec := httptest.NewRecorder()
			m := &memberWriter{w: rec, naming: nameMember, paths: memberPaths}
			m.setMember("fake/m1", "m1")
			m.Header().Set("Content-Type", "text/event-stream")
			m.WriteHeader(200)
			buf := make([]byte, piece)
			held := 0
			for at := 0; at < len(stream); at += piece {
				k := copy(buf, stream[at:])
				m.Write(buf[:k])
				for j := range buf[:k] {
					buf[j] = 'X' // the caller's buffer is written over
				}
				held = max(held, cap(m.buf))
			}
			m.finish()
			return rec.Body.String(), held
		}
		whole, _ := run(len(stream))
		if want := strings.ReplaceAll(stream, `"model":"m1"`, `"model":"fake/m1"`); whole != want {
			t.Fatalf("eol %q read whole:\n%q\nwant\n%q", eol, whole, want)
		}
		for piece := 1; piece <= 600; piece++ {
			if got, _ := run(piece); got != whole {
				t.Fatalf("eol %q in pieces of %d:\n%q\nwant\n%q", eol, piece, got, whole)
			}
		}
		long := memberStreamOf(4000, eol)
		stream = long
		if _, held := run(32 << 10); held > 4<<10 {
			t.Errorf("eol %q: held %d bytes writing a %d-byte stream in 32 KB pieces, more than a cut line", eol, held, len(long))
		}
	}
}

func TestReplyKeepsClientModelSpelling(t *testing.T) {
	fresh(t)
	const served = "glm-5.3-20260201"
	for _, id := range []string{"a", "b"} {
		serveOn(t, id, "key", []string{"glm-5.3"}, servedBy(provider.Chat, served))
	}
	for _, g := range provider.Groups() {
		if g.Ref() == "auto/glm-5.3" && g.Disabled {
			if err := provider.SwitchGroup(g.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := New().Handler()
	for _, c := range []struct{ asked, route string }{
		{"auto/glm-5.3", "group/auto-glm-5-3"},
		{"b~glm-5.3", "b/glm-5.3"},
	} {
		for _, stream := range []bool{false, true} {
			for _, name := range []string{"asked", "member", "vendor"} {
				body := fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, c.asked, stream)
				req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
				req.Header.Set(responseModelHeader, name)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != 200 {
					t.Fatalf("%s: %d %s", c.asked, rec.Code, rec.Body)
				}
				u := lastUsage(t)
				if u.Requested != c.route || u.Served != served || u.Model != "glm-5.3" {
					t.Fatalf("%s logged as requested=%q served=%q model=%q", c.asked, u.Requested, u.Served, u.Model)
				}
				want := map[string]string{"asked": c.asked, "member": u.Provider + "/" + u.Model, "vendor": served}[name]
				got := modelsNamed(rec.Body.String(), stream)
				if len(got) == 0 {
					t.Fatalf("%s has no model in its reply", c.asked)
				}
				for _, m := range got {
					if m != want {
						t.Errorf("%s stream=%t %s: reply model %q, want %q", c.asked, stream, name, m, want)
					}
				}
			}
		}
	}
}
