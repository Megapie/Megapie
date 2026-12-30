package gateway

import (
	"strings"
	"testing"
)

func TestTopEditsLeaveTheConversationAlone(t *testing.T) {
	body := []byte(`  { "model":1, "m\u006fdel": 2, "tools" : [ {"z":"<x>", "a":1.00e3} ] }  `)
	want := `  { "model":3, "m\u006fdel": 3, "tools" : [ {"z":"<x>", "a":1.00e3} ] }  `
	if got := withMembers(body, map[string][]byte{"model": []byte("3"), "absent": []byte("4")}); string(got) != want {
		t.Errorf("replacing existing: %s", got)
	}
	if got := rewriteTopMember(body, "model", func(old []byte) ([]byte, bool) {
		if string(old) != "2" {
			t.Errorf("read %s, want the last value", old)
		}
		return []byte("3"), true
	}); string(got) != want {
		t.Errorf("changing one: %s", got)
	}
	set := map[string]any{"model": 3, "b": true, "a": "<&>"}
	got := withTopMembers(body, set)
	if string(got) != `  {"a":"<&>","b":true,`+want[3:] {
		t.Errorf("adding: %s", got)
	}
	if again := withTopMembers(got, set); !sameSlice(again, got) {
		t.Error("identical choices copied the whole conversation")
	}
}

func TestMemberValueCannotAddOtherFields(t *testing.T) {
	body := []byte(`{"model":"a", "stream":false}`)
	for _, invalid := range []string{
		`"b","other":2`, `[]]`, ``, strings.Repeat("[", jsonMaxDepth) + strings.Repeat("]", jsonMaxDepth),
	} {
		got := withMembers(body, map[string][]byte{"model": []byte(invalid), "stream": []byte("true")})
		if !sameSlice(got, body) {
			t.Errorf("accepted an invalid value: %.90s", got)
		}
	}
	for _, edits := range [][]rawEdit{
		{{at: -2, end: -1, raw: " ", with: "1"}},
		{{at: 9, end: len(body) + 1, raw: "a", with: "4"}},
		{{at: 9, end: 12, raw: `"a"`, with: `"b"`}, {at: 10, end: 11, raw: "a", with: "c"}},
		{{at: 9, end: 12, raw: `"a"`, with: `]`}},
	} {
		if got := editedBody(body, edits); !sameSlice(got, body) {
			t.Errorf("invalid edits changed the request: %s", got)
		}
	}
}
