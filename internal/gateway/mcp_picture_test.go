package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// failureAsBefore is what mcpFailure read a result's failure from: the whole
// result through encoding/json, there and back.
func failureAsBefore(result any) string {
	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	b, err := json.Marshal(result)
	if err != nil || json.Unmarshal(b, &res) != nil || !res.IsError {
		return ""
	}
	for _, c := range res.Content {
		if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
			return c.Text
		}
	}
	return "failed"
}

// TestMCPFailureOfAServersAnswer: a server's answer is told failed or not as
// it was read whole, the odd ones and broken ones too.
func TestMCPFailureOfAServersAnswer(t *testing.T) {
	answers := []string{
		`{"content":[{"type":"text","text":"hi"}]}`,
		`{"content":[{"type":"text","text":"hi"}],"isError":false}`,
		`{"content":[{"type":"text","text":"no such page"}],"isError":true}`,
		`{"isError":true,"content":[{"type":"image","data":"AAAA"},{"type":"text","text":" "},{"type":"text","text":"down"}]}`,
		`{"isError":true}`,
		`{"isError":true,"isError":false}`, `{"isError":false,"isError":true}`,
		`{"ISERROR":true}`, `{"is\u0045rror":true}`, `{"iſError":true}`,
		`{"isError":"true"}`, `{"isError":1}`, `{"isError":null}`,
		`{"isError":true,"content":"text"}`, `{"content":{"isError":true}}`,
		` { "isError" : true , "content" : [ ] } `, `{"isError" : false}`,
		`{"isError":true,}`, `{"isError":true} more`, `{"content":[}`,
		`[{"isError":true}]`, `null`, `true`, `"isError"`, `5`, ``, `{}`,
	}
	check := func(a string) {
		t.Helper()
		if got, want := mcpFailure(json.RawMessage(a), nil), failureAsBefore(json.RawMessage(a)); got != want {
			t.Fatalf("%q: %q, read whole %q", a, got, want)
		}
	}
	failed := 0
	for _, a := range answers {
		check(a)
		if mcpFailure(json.RawMessage(a), nil) != "" {
			failed++
		}
	}
	if failed < 6 {
		t.Errorf("%d of them failed: the list checks little", failed)
	}
	rnd := rand.New(rand.NewPCG(5, 6))
	const odd = "{}[]\",:\\ utrefals1\n\xff"
	for i := range 40000 {
		b := []byte(answers[i%len(answers)])
		if len(b) == 0 {
			continue
		}
		if at := rnd.IntN(len(b)); i%2 == 0 {
			b[at] = odd[rnd.IntN(len(odd))]
		} else {
			b = append(b[:at], b[at+1:]...)
		}
		check(string(b))
	}
}

// TestMCPFailureReadsNoPicture: an answer that worked is looked through where
// it is, its picture not read into anything of its own.
func TestMCPFailureReadsNoPicture(t *testing.T) {
	const size = 1 << 20
	raw := json.RawMessage(`{"content":[{"type":"image","data":"` + strings.Repeat("A", size) + `"}],"isError":false}`)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 8 {
		if got := mcpFailure(raw, nil); got != "" {
			t.Fatalf("a result that worked: %q", got)
		}
	}
	runtime.ReadMemStats(&after)
	if each := (after.TotalAlloc - before.TotalAlloc) / 8; each > size/4 {
		t.Errorf("%d bytes allocated a look through %d", each, len(raw))
	}
}

// TestWriteReplyIsWriteJSON: a reply goes out in the bytes writeJSON wrote,
// with its length said, whatever a server's own result looks like.
func TestWriteReplyIsWriteJSON(t *testing.T) {
	long := strings.Repeat("iVBOR+/0", rawReplyMin/8)
	for name, reply := range map[string]any{
		"little":       map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(`1`), "result": map[string]any{"ok": true}},
		"a list":       []any{map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(`1`), "result": map[string]any{}}},
		"an error":     map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(`"a"`), "error": map[string]any{"code": -1, "message": "<no>"}},
		"big":          rawReply(`3`, `{"content":[{"type":"image","data":"`+long+`"}]}`),
		"big, a word":  rawReply(`"a<b>&\u0041"`, `{"content":[{"type":"text","text":"<b> \" \\ é `+long+`"}]}`),
		"spaces":       rawReply(`3`, `{"content": [{"type":"image","data":"`+long+`"}]}`),
		"a line end":   rawReply(`3`, `{"content":[{"type":"image","data":"`+long+"\"}]\n}"),
		"line seps":    rawReply(`3`, "{\"text\":\"\u2028\u2029"+long+`"}`),
		"broken":       rawReply(`3`, `{"content":[{"type":"image","data":"`+long+`"}]`),
		"broken id":    rawReply(`{`, `{"data":"`+long+`"}`),
		"spaced id":    rawReply(` 3 `, `{"data":"`+long+`"}`),
		"no id":        rawReply(``, `{"data":"`+long+`"}`),
		"id not raw":   map[string]any{"jsonrpc": "2.0", "id": 7, "result": json.RawMessage(`{"data":"` + long + `"}`)},
		"another part": map[string]any{"jsonrpc": "2.0", "extra": 1, "result": json.RawMessage(`{"data":"` + long + `"}`)},
		"not 2.0":      map[string]any{"jsonrpc": "1.0", "id": json.RawMessage(`1`), "result": json.RawMessage(`{"data":"` + long + `"}`)},
	} {
		want, got := httptest.NewRecorder(), httptest.NewRecorder()
		writeJSON(want, http.StatusOK, reply)
		writeReply(got, reply)
		if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
			t.Errorf("%s: %d, %d bytes; writeJSON %d, %d bytes", name, got.Code, got.Body.Len(), want.Code, want.Body.Len())
		}
		if ct := got.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: a %q", name, ct)
		}
		if n := got.Header().Get("Content-Length"); got.Body.Len() > 0 && n != strconv.Itoa(got.Body.Len()) {
			t.Errorf("%s: %q bytes said, %d written", name, n, got.Body.Len())
		}
	}
}

func rawReply(id, result string) map[string]any {
	m := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": json.RawMessage(result)}
	if id == "" {
		m["id"] = json.RawMessage(nil)
	}
	return m
}

func marshalled(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// shotOf is a window w×h as a browser's picture of it.
func shotOf(t testing.TB, w, h int, as string) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{uint8(200 + x*40/w), uint8(210 - y*60/h), 230, 255}
			if y%26 > 12 && x/9%7 != 3 {
				c = color.RGBA{40, 40, uint8(50 + x%9), 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	var err error
	if as == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 80})
	}
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}
