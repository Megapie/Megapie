package gateway

import (
	"bytes"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestDeveloperRoleRewritesOnlyMessageRoles(t *testing.T) {
	for _, tc := range []struct {
		api        string
		field      string
		body, want string
	}{
		{"chat", "messages",
			`{ "messages": [{"role":"developer", "content":"<a>&"}, {"role":"user","content":"developer"}], "n": 1.2300e+4 }`,
			`{ "messages": [{"role":"system", "content":"<a>&"}, {"role":"user","content":"developer"}], "n": 1.2300e+4 }`},
		{"chat escape", "messages",
			`{"messages":[{"role":"\u0064eveloper","content":"instruction"}]}`,
			`{"messages":[{"role":"system","content":"instruction"}]}`},
		{"responses", "input",
			`{ "input": [{"type":"message","role":"developer","content":"<b>&"}, {"type":"tool_result","role":"developer"},{"role":"developer","content":"last"}], "role":"developer" }`,
			`{ "input": [{"type":"message","role":"system","content":"<b>&"}, {"type":"tool_result","role":"developer"},{"role":"system","content":"last"}], "role":"developer" }`},
		{"responses escape", "input",
			`{"input":[{"type":"mess\u0061ge","r\u006fle":"develope\u0072"}]}`,
			`{"input":[{"type":"mess\u0061ge","r\u006fle":"system"}]}`},
	} {
		t.Run(tc.api, func(t *testing.T) {
			in := []byte(tc.body)
			if got := string(developerAsSystem(in, tc.field)); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			if string(in) != tc.body {
				t.Fatal("changed request retained for the next provider")
			}
		})
	}
}

func BenchmarkDeveloperRole(b *testing.B) {
	for _, tc := range []struct {
		proto provider.Protocol
		field string
	}{
		{provider.Chat, "messages"}, {provider.Responses, "input"},
	} {
		b.Run(string(tc.proto), func(b *testing.B) {
			body := largeConversation(tc.proto, "p/m", 50000)
			body = bytes.Replace(body, []byte(`"role":"user"`), []byte(`"role":"developer"`), 1)
			b.ReportAllocs()
			for b.Loop() {
				if len(developerAsSystem(body, tc.field)) == len(body) {
					b.Fatal("role unchanged")
				}
			}
		})
	}
}
