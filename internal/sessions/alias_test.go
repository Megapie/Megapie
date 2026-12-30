package sessions

import (
	"testing"
)

// aliasMsg is a line of a Claude Code reply by model.
func aliasMsg(id, model, at string, in int) string {
	return `{"type":"assistant","isSidechain":false,"message":{"model":"` + model + `","id":"` + id + `","role":"assistant","content":[],"usage":{"input_tokens":` + itoa(in) + `,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}},"timestamp":"` + at + `","cwd":"/work/alias","sessionId":"44444444-2222-3333-4444-555555555555"}` + "\n"
}

// Aliasing a Stats made for the read never writes into the slices its days
// and sessions were given: a memo's copy stays as it was.
func TestAliasOwnedLeavesSharedSlicesAlone(t *testing.T) {
	alias := func(m string) string {
		if m == "b-model" {
			return "a-model"
		}
		return m
	}
	in := Stats{
		Days: []Day{{Date: "2026-09-25", Usage: []Usage{
			{Agent: "x", Cwd: "/w", Model: "a-model", Tokens: Tokens{Input: 1}, Cost: 1, Priced: true},
			{Agent: "x", Cwd: "/w", Model: "b-model", Tokens: Tokens{Input: 2}, Cost: 2, Priced: false},
			{Agent: "x", Cwd: "/v", Model: "b-model", Tokens: Tokens{Input: 4}, Cost: 4, Priced: true},
		}}},
		Sessions: []Summary{{Key: "x:1", Models: []string{"b-model", "c-model", "a-model"}, ModelEffort: []ModelEffort{
			{Model: "a-model", Effort: "high", Tokens: Tokens{Input: 1}, Reasoning: 1, Cost: 1, Priced: true},
			{Model: "b-model", Effort: "high", Tokens: Tokens{Input: 2}, Reasoning: 2, Cost: 2, Priced: true},
		}}},
	}
	memo := Stats{Days: []Day{in.Days[0]}, Sessions: []Summary{in.Sessions[0]}}
	out := in
	aliasOwned(&out, alias)
	in = memo
	u := out.Days[0].Usage
	if len(u) != 2 || u[0].Model != "a-model" || u[0].Input != 3 || u[0].Cost != 3 || u[0].Priced || u[1].Cwd != "/v" || u[1].Model != "a-model" {
		t.Fatalf("usage: %+v", u)
	}
	if m := out.Sessions[0].Models; len(m) != 2 || m[0] != "a-model" || m[1] != "c-model" {
		t.Fatalf("models: %v", m)
	}
	if e := out.Sessions[0].ModelEffort; len(e) != 1 || e[0].Input != 3 || e[0].Reasoning != 3 || !e[0].Priced {
		t.Fatalf("efforts: %+v", e)
	}
	if in.Days[0].Usage[1].Model != "b-model" || in.Days[0].Usage[0].Input != 1 || in.Sessions[0].Models[0] != "b-model" || in.Sessions[0].ModelEffort[0].Input != 1 {
		t.Fatalf("input changed: %+v", in)
	}
}
