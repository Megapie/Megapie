package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// TestEventHeadReads: an event's few members are found wherever they
// stand, and an event that could be read two ways is left to the readers
// that decide it.
func TestEventHeadReads(t *testing.T) {
	var h eventHead
	ev := `{"type" : "response.output_text.delta","sequence_number":12,"item_id":"msg_1","output_index":3,"content_index":1,"delta":"a \"type\" {","logprobs":[],"obfuscation":"x"}`
	if !h.read([]byte(ev)) || h.more {
		t.Fatalf("not read: %+v", h)
	}
	if n, ok := h.number(h.seq); !ok || n != 12 {
		t.Errorf("sequence_number %d %v", n, ok)
	}
	got := []string{h.typed(), h.get(h.id).String(), h.get(h.out).Raw, h.get(h.part).Raw, h.get(h.delta).String()}
	if want := []string{"response.output_text.delta", "msg_1", "3", "1", `a "type" {`}; !reflect.DeepEqual(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
	if !h.is("response.output_text.delta") || h.is("response.output_text.done") || h.is("delta") {
		t.Error("is told the type wrong")
	}
	if h.index.there() || h.get(h.index).Exists() {
		t.Error("an index the event has not")
	}
	if !h.read([]byte(`{"delta":"b","type":"x","usage":{"type":"y"}}`)) || !h.more || h.typed() != "x" || h.seq.there() {
		t.Errorf("a member more: %+v", h)
	}
	for _, typ := range []string{`"a\u0062"`, `5`, `null`, `{"type":"x"}`} {
		if !h.read([]byte(`{"type":`+typ+`}`)) || h.typed() != "" || h.is("ab") || h.is("x") {
			t.Errorf("type %s read as %q", typ, h.typed())
		}
	}
	if !h.read([]byte(`{"type":151}`)) || h.is("5") {
		t.Error("a number is a type")
	}
	for _, seq := range []string{`"1"`, `1.0`, `-1`, `1e3`, `null`, `1234567890123456`} {
		if !h.read([]byte(`{"sequence_number":` + seq + `}`)) {
			t.Fatalf("number %s not read", seq)
		}
		if n, ok := h.number(h.seq); ok {
			t.Errorf("number %s read as %d", seq, n)
		}
	}
	for _, ev := range []string{
		``, `[]`, `"type"`, `{`, `{}x`, `{} {}`, `{"type":"x"`, `{"type":"x",}`, `{"type" "x"}`, `{type:"x"}`, `{"type":"x"}}`,
		`{"type":"a","type":"b"}`, `{"delta":"a","index":0,"delta":"b"}`, `{"item_id":"a","item_id":"b"}`,
		`{"ty\u0070e":"x"}`, `{"type":"x","a\\b":1}`,
		`{"type":"x","delta":"` + strings.Repeat("a", validMemoMin) + `"}`,
	} {
		if h.read([]byte(ev)) {
			t.Errorf("read %.60s", ev)
		}
	}
}

// TestEventHeadPiece: a Messages delta is a piece only when it is its type
// and the string of that type, no more.
func TestEventHeadPiece(t *testing.T) {
	for _, c := range []struct{ delta, typ, said string }{
		{`{"type":"text_delta","text":"a\nb"}`, "text_delta", "a\nb"},
		{`{"text":"", "type":"text_delta"}`, "text_delta", ""},
		{`{"type":"input_json_delta","partial_json":"{\"a\""}`, "input_json_delta", `{"a"`},
		{`{"type":"thinking_delta","thinking":"hm"}`, "thinking_delta", "hm"},
		{`{"type":"signature_delta","signature":"EqQB"}`, "signature_delta", "EqQB"},
		{`{"type":"text_delta","thinking":"hm"}`, "", ""},
		{`{"type":"text_delta","text":5}`, "", ""},
		{`{"type":"text_delta","text":null}`, "", ""},
		{`{"type":"text_delta","Text":"a"}`, "", ""},
		{`{"type":"text_delta","text":"a","text":"b"}`, "", ""},
		{`{"type":"text_delta","type":"text_delta"}`, "", ""},
		{`{"type":"text_delta","text":"a","citations":[]}`, "", ""},
		{`{"type":"text_delta"}`, "", ""},
		{`{"type":"citations_delta","citation":{}}`, "", ""},
		{`{"stop_reason":"end_turn","stop_sequence":null}`, "", ""},
		{`{"te\u0078t":"a","type":"text_delta"}`, "", ""},
		{`{}`, "", ""},
		{`"text"`, "", ""},
	} {
		var h eventHead
		if !h.read([]byte(`{"type":"content_block_delta","index":0,"delta":` + c.delta + `}`)) {
			t.Fatalf("not read: %s", c.delta)
		}
		typ, said, ok := h.piece()
		if ok != (c.typ != "") || ok && (typ != c.typ || said.String() != c.said) {
			t.Errorf("%s: %q %q %v", c.delta, typ, said.String(), ok)
		}
	}
	var h eventHead
	if h.read([]byte(`{"type":"content_block_delta"}`)); h.delta.there() {
		t.Error("a delta the event has not")
	}
	if _, _, ok := h.piece(); ok {
		t.Error("a piece of no delta")
	}
}

// plainDeltas are replies of every kind of delta a stage reads in place,
// with what makes a stage hold, cut or number them.
func plainDeltas(proto provider.Protocol) [][]string {
	if proto == provider.Anthropic {
		start := func(i int, block string) string {
			return fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, block)
		}
		delta := func(i int, typ, key, s string) string {
			b, _ := marshalPlain(s)
			return fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":%q,%q:%s}}`, i, typ, key, b)
		}
		text := func(i int, says ...string) []string {
			evs := []string{start(i, `{"type":"text","text":""}`)}
			for _, s := range says {
				evs = append(evs, delta(i, "text_delta", "text", s))
			}
			return append(evs, fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
		}
		join := func(all ...[]string) []string {
			evs := []string{`{"type":"message_start","message":{"id":"msg_1","model":"m","role":"assistant","content":[],"usage":{"input_tokens":3}}}`}
			for _, a := range all {
				evs = append(evs, a...)
			}
			return append(evs, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}`, `{"type":"message_stop"}`)
		}
		think := []string{start(0, `{"type":"thinking","thinking":""}`), delta(0, "thinking_delta", "thinking", "hm <tool_call>"), delta(0, "signature_delta", "signature", "Eq"), `{"type":"content_block_stop","index":0}`}
		use := []string{start(1, `{"type":"tool_use","id":"t1","name":"Read","input":{}}`), delta(1, "input_json_delta", "partial_json", `{"path":`), delta(1, "input_json_delta", "partial_json", `"a"}`), `{"type":"content_block_stop","index":1}`}
		found := []string{start(1, `{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}`), delta(1, "input_json_delta", "partial_json", `{"query":"q"}`), `{"type":"content_block_stop","index":1}`}
		return [][]string{
			join(text(0, "Hello", " world", "\n", "\n", " and", " a < b", " é🐦", "")),
			join(text(0, "I read", " it <", "tool", "_call>\n{\"name\":\"Read\",", "\"arguments\":{\"path\":\"a\"}}\n", "</tool_call>")),
			join(text(0, "it <", "b>", " \n", " \n", "<tool", " of")),
			join(think, text(1, "then ", "text")),
			join(text(0, "first", "\n"), use),
			join(text(0, "look"), found, text(2, "found")),
			join(append(text(0, "one"), delta(7, "text_delta", "text", "of no block"))),
			join(text(0, "it ends", " <tool")),
			join([]string{start(0, `{"type":"text","text":""}`), delta(0, "text_delta", "text", "one"), delta(5, "text_delta", "text", " <tool"),
				delta(0, "text_delta", "text", " two"), `{"type":"content_block_stop","index":0}`}),
			join([]string{start(0, `{"type":"text","text":""}`), `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a","stop_reason":"refusal"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"b"},"usage":{"output_tokens":50,"magpie_searches":2}}`, `{"type":"content_block_stop","index":0}`}),
			join([]string{start(0, `{"type":"server_tool_use","id":"s1","name":"deepseek_web_search","input":{}}`), delta(0, "input_json_delta", "partial_json", `{"query":`),
				delta(0, "input_json_delta", "partial_json", `"q"}`), `{"type":"content_block_stop","index":0}`}),
		}
	}
	item := func(i int, s string) string {
		return fmt.Sprintf(`{"type":"response.output_item.added","sequence_number":@,"output_index":%d,"item":%s}`, i, s)
	}
	msg := func(i int) string {
		return item(i, fmt.Sprintf(`{"id":"msg_%d","type":"message","role":"assistant","content":[]}`, i))
	}
	text := func(i int, id string, says ...string) (evs []string) {
		for _, s := range says {
			b, _ := marshalPlain(s)
			evs = append(evs, fmt.Sprintf(`{"type":"response.output_text.delta","sequence_number":@,"item_id":%q,"output_index":%d,"content_index":0,"delta":%s,"logprobs":[]}`, id, i, b))
		}
		return evs
	}
	join := func(whole bool, all ...[]string) []string {
		evs := []string{`{"type":"response.created","sequence_number":@,"response":{"id":"resp_1","created_at":17,"model":"m","status":"in_progress","output":[]}}`}
		for _, a := range all {
			evs = append(evs, a...)
		}
		if whole {
			evs = append(evs, `{"type":"response.completed","sequence_number":@,"response":{"id":"resp_1","model":"m","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":4}}}`)
		}
		return evs
	}
	call := []string{item(1, `{"id":"fc_1","type":"function_call","call_id":"c1","name":"Read","arguments":""}`),
		`{"type":"response.function_call_arguments.delta","sequence_number":@,"item_id":"fc_1","output_index":1,"delta":"{\"path\":"}`,
		`{"type":"response.function_call_arguments.delta","sequence_number":@,"item_id":"other","output_index":1,"delta":"\"a\"}"}`}
	think := []string{item(0, `{"id":"rs_0","type":"reasoning","summary":[]}`), `{"type":"response.reasoning_summary_text.delta","sequence_number":@,"item_id":"rs_0","output_index":0,"summary_index":0,"delta":"hm"}`}
	written := []string{"I read", " it <", "tool", "_call>\n{\"name\":\"Read\",", "\"arguments\":{\"path\":\"a\"}}\n", "</tool_call>"}
	// the reply's end lists a message
	listed := `{"type":"response.completed","sequence_number":@,"response":{"id":"resp_1","model":"m","status":"completed","output":[{"id":"msg_0","type":"message","role":"assistant","content":[{"type":"output_text","text":"of no item"}]}]}}`
	// events of another item come between a piece kept back and the next
	between := []string{item(1, `{"id":"rs_1","type":"reasoning","summary":[]}`), `{"type":"response.reasoning_summary_text.delta","sequence_number":@,"item_id":"rs_1","output_index":1,"summary_index":0,"delta":"=============================="}`,
		`{"type":"response.reasoning_summary_text.done","sequence_number":@,"item_id":"rs_1","output_index":1,"summary_index":0,"text":"=============================="}`}
	return [][]string{
		join(true, []string{msg(0)}, text(0, "msg_0", "kept", " <tool"), between, text(0, "msg_0", " back")),
		join(true, []string{msg(0)}, text(0, "msg_0", "Hello", " world", "\n", "\n", " and", " a < b", " é🐦", "")),
		join(false, []string{msg(0)}, text(0, "msg_0", "cut", " short")),
		join(true, []string{msg(0)}, text(0, "other", "ids", " that", " differ")),
		join(true, text(0, "msg_0", "of no", " item")),
		join(true, []string{msg(0)}, text(0, "msg_0", written...), []string{msg(1)}, text(1, "msg_1", "and", " more")),
		join(false, think, []string{msg(1)}, text(1, "msg_1", "it <", "b>", " \n", " \n", "<tool", " of")),
		join(true, []string{msg(0)}, text(0, "msg_0", "then", "\n"), call),
		join(false, []string{msg(0)}, text(0, "msg_0", "then"), call),
		join(false, []string{msg(0)}, text(0, "msg_0", "it ends", " <tool")),
		join(true, []string{msg(0)}, text(0, "msg_0", "it ends", " <tool")),
		join(true, text(4, "msg_4", written...)),
		join(false, text(0, "msg_0", "of no", " item"), []string{listed}),
		join(false, think, text(0, "rs_0", "no", " message")),
		// said after the end of an item magpie ended itself
		append(join(true, []string{msg(0)}, text(0, "msg_0", "ended")), text(0, "msg_0", "said", " late")...),
		join(true, []string{msg(0)}, text(0, "msg_0", "one"), []string{
			`{"type":"response.output_text.delta","sequence_number":@,"item_id":"msg_0","output_index":0,"content_index":0,"delta":"two","item":{"id":"other","type":"message"}}`,
			`{"type":"response.output_text.delta","sequence_number":@,"item_id":"msg_0","output_index":0,"content_index":0,"delta":"three","response":{"id":"resp_2","reasoning":{"context":"all_turns"}}}`}),
	}
}

// readOddly is the event data with a member more, named so that only the
// readers of a whole event read it.
func readOddly(data string) string { return `{"z\u007a":0,` + data[1:] }

// madeID is the id of a call magpie read out of a text, a new one each time.
var madeID = regexp.MustCompile(`"(call|fc)_(text_\d+|[0-9a-f]{24})"`)

// eventsOf is each event of b as its name and one canonical value, without
// readOddly's member and made-up ids.
func eventsOf(t *testing.T, b []byte) (out []string) {
	t.Helper()
	for len(b) > 0 {
		n := eventEnd(b)
		if n < 0 {
			t.Fatalf("not an event: %.200q", b)
		}
		var v map[string]any
		if err := decodeNumbers(eventData(b[:n]), &v); err != nil {
			t.Fatalf("%v: %.200q", err, b[:n])
		}
		delete(v, "zz")
		c, _ := marshalPlain(v)
		name, _, _ := bytes.Cut(b[:n], []byte("\n"))
		out, b = append(out, string(name)+" "+madeID.ReplaceAllString(string(c), `"$1"`)), b[n:]
	}
	return out
}

// TestPlainDeltasReadAsOthers: each stage of a streamed reply makes of a
// delta it reads in place what it makes of one it reads whole, with what
// it holds of a delta its own once the reader's buffer is written again.
func TestPlainDeltasReadAsOthers(t *testing.T) {
	type stage interface {
		write([]byte) []byte
		flush() []byte
	}
	stages := map[provider.Protocol]map[string]func() stage{
		provider.Responses: {
			"item ids": func() stage { return &idTidy{} },
			"unended":  func() stage { return &unendedTidy{} },
		},
	}
	for proto, all := range stages {
		for i, evs := range plainDeltas(proto) {
			for numbered, number := range map[string]func(n int) string{
				"":           nil,
				"2n":         func(n int) string { return fmt.Sprint(n * 2) },
				"going back": func(n int) string { return fmt.Sprint(n * 5 % 7) },
				"halves":     func(n int) string { return fmt.Sprintf("%d.5", n) },
			} {
				if proto == provider.Anthropic && number != nil {
					continue
				}
				var plain, odd []string
				for n, data := range evs {
					if number != nil {
						data = strings.Replace(data, "@", number(n), 1)
					} else {
						data = strings.Replace(data, `"sequence_number":@,`, "", 1)
					}
					var typ struct{ Type string }
					if json.Unmarshal([]byte(data), &typ) != nil {
						t.Fatalf("bad event %s", data)
					}
					plain = append(plain, "event: "+typ.Type+"\ndata: "+data+"\n\n")
					odd = append(odd, "event: "+typ.Type+"\ndata: "+readOddly(data)+"\n\n")
				}
				for name, begin := range all {
					run := func(evs []string) (out []byte) {
						s := begin()
						buf := make([]byte, 0, 1<<10)
						for _, ev := range evs {
							buf = append(buf[:0], ev...)
							out = append(out, s.write(buf)...)
							for i := range buf {
								buf[i] = '#'
							}
						}
						return append(out, s.flush()...)
					}
					got, want := eventsOf(t, run(plain)), eventsOf(t, run(odd))
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s %s, reply %d, numbered %q:\n%s\nwant\n%s", proto, name, i, numbered, strings.Join(got, "\n"), strings.Join(want, "\n"))
					}
				}
				sniffed := func(evs []string, probed bool) (at []string) {
					s := newSniffer(proto, "text/event-stream")
					if probed {
						s.probe = &probeTail{proto: proto}
						defer func() {
							at = append(at, fmt.Sprintf("%v %v %v %v %v", s.probe.invalid, s.probe.started, s.probe.items, s.probe.pending, s.probe.blocks))
						}()
					}
					for _, ev := range evs {
						s.write([]byte(ev))
						waiting := map[int]string{}
						for i, p := range s.found.pending {
							waiting[i] = p.id + " " + p.kind + " " + p.input.String()
						}
						at = append(at, fmt.Sprintf("%+v %+v %v %d %d %d %v %v %q %q", s.u, s.resp, s.found.ids, s.found.anon, s.found.listed, s.found.said, waiting, s.ended, s.failed, s.served))
					}
					return append(at, fmt.Sprintf("%+v", s.usage()))
				}
				for _, probed := range []bool{false, true} {
					if got, want := sniffed(plain, probed), sniffed(odd, probed); !reflect.DeepEqual(got, want) {
						t.Errorf("%s sniffed, reply %d, numbered %q, probed %v:\n%s\nwant\n%s", proto, i, numbered, probed, strings.Join(got, "\n"), strings.Join(want, "\n"))
					}
				}
				said := func(evs []string) (at []string) {
					for _, ev := range evs {
						content, spoke, reasoning, hidden, n := timingParts([]byte(ev))
						at = append(at, fmt.Sprintf("%v %v %v %v %d", content, spoke, reasoning, hidden, n))
					}
					return at
				}
				if got, want := said(plain), said(odd); !reflect.DeepEqual(got, want) {
					t.Errorf("%s said, reply %d, numbered %q:\n%s\nwant\n%s", proto, i, numbered, strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			}
		}
	}
}

func TestBrokenDeltaSaysNothing(t *testing.T) {
	for _, data := range []string{
		`{"type":"response.output_text.delta","delta":"a"`,
		`{"type":"response.output_text.delta","delta":"a","n":}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}`,
	} {
		ev := []byte("data: " + data + "\n\n")
		if content, spoke, reasoning, hidden, n := timingParts(ev); content || spoke || reasoning || hidden || n != 0 {
			t.Errorf("%s is timed as %v %v %v %v %d", data, content, spoke, reasoning, hidden, n)
		}
	}
}
