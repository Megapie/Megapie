package redact

import (
	"strings"
	"testing"
	"unsafe"
)

// A body that isn't JSON (a cut one) with nothing to take out is given
// back as it came, not joined and copied again; one with a key still
// has it taken out, line by line.
func TestScrubJSONTextUnchangedIsTheBody(t *testing.T) {
	body := []byte(`{"choices":[{"delta":{"content":"` + strings.Repeat("plain words ", 2000) + "\nmore\n")
	out := ScrubJSON(body)
	if string(out) != string(body) || unsafe.SliceData(out) != unsafe.SliceData(body) {
		t.Fatalf("an unchanged text body was copied (%d bytes, same memory %v)", len(out), unsafe.SliceData(out) == unsafe.SliceData(body))
	}
	const key = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"
	secret := []byte("first line\nAuthorization: Bearer " + key + "\n{\"cut")
	got := string(ScrubJSON(secret))
	if strings.Contains(got, key) || !strings.HasPrefix(got, "first line\n") || !strings.HasSuffix(got, "\n{\"cut") {
		t.Fatalf("a key in a text body: %q", got)
	}
}

func TestScrubKeepsUnmatchedText(t *testing.T) {
	text := strings.Repeat("Use the key to read the token count.\n", 1024)
	if got := Scrub(text); got != text || unsafe.StringData(got) != unsafe.StringData(text) {
		t.Fatalf("text with no credentials was replaced (%d bytes)", len(text))
	}
}

func TestScrubMixedStream(t *testing.T) {
	const first = "event: delta\r\ndata: {\"text\":\"plain\"}\r\n\r\n"
	const last = "\ndata: [DONE]\n"
	input := first + `data:{"api\u005fkey":"example","text":"Bearer sample"}` + "\t\r\n" +
		"data: {\"text\":\"api_Key=sample baſic abc\"}\n" + last + `{"password":"sample`
	want := first + `data: {"api\u005fkey":"[REDACTED]","text":"Bearer [REDACTED]"}` + "\r\n" +
		"data: {\"text\":\"api_Key=[REDACTED] baſic [REDACTED]\"}\n" + last + `{"password":"[REDACTED]`
	body := []byte(input)
	got := ScrubJSON(body)
	if string(got) != want || string(body) != input {
		t.Fatalf("mixed stream after redaction: %q", got)
	}
}

func BenchmarkScrubBodies(b *testing.B) {
	content := strings.Repeat("r", 256<<10)
	for _, tc := range []struct{ name, text string }{
		{"cut", content},
		{"words", strings.Repeat("token count and key points ", 8192)},
		{"json", `{"message":"` + content + `"}`},
		{"stream", strings.Repeat("data: {\"answer\":\"text\"}\r\n\r\n", 4096)},
		{"credential", `{"content":"` + content + `","api_key":"example"}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			body := []byte(tc.text)
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				ScrubJSON(body)
			}
		})
	}
}
