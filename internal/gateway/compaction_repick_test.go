package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A conversation answered before magpie kept which compaction it goes on
// from isn't moved for what isn't known, and is from the next one on; a
// side question of the session's holds no summary, and doesn't make the
// one the conversation goes on from look new; what is known outlives a
// restart.
func TestCompactionKnownFromTheAnswer(t *testing.T) {
	fresh(t)
	c := candidate{rest: "b", model: "m", p: provider.Provider{ID: "b", Key: "kb"}}
	const key = "group:r|cc-1"
	of := func() stick {
		sticks.Lock()
		defer sticks.Unlock()
		return sticks.m[key]
	}
	answer := func(summed uint64) {
		answeredStanding(key, &c, 1, Usage{Input: 9000}, false, true, time.Now(), summed)
	}
	sticks.Lock()
	sticks.m[key] = stick{rest: "b", who: c.who(), model: "m", turn: 1, at: time.Now()}
	sticks.Unlock()
	if of().resummed(7) {
		t.Error("a conversation from an older file counts as compacted")
	}
	answer(0)
	if of().resummed(7) {
		t.Error("a request without a summary made the older file's known")
	}
	answer(7)
	if st := of(); st.resummed(7) || !st.resummed(8) || st.resummed(0) {
		t.Errorf("after an answer: %+v", st)
	}
	answer(0) // Claude Code's title
	if st := of(); st.resummed(7) || !st.resummed(8) {
		t.Errorf("after a side question: %+v", st)
	}
	st := of()
	b, err := appendSavedStick(nil, &st)
	if err != nil {
		t.Fatal(err)
	}
	var saved savedStick
	if err := json.Unmarshal(b, &saved); err != nil || saved.Summed != 7 {
		t.Errorf("saved as %s: %+v, %v", b, saved, err)
	}
	const other = "group:r|cc-2"
	answeredStanding(other, &c, 1, Usage{Input: 9000}, false, false, time.Now(), 0)
	sticks.Lock()
	first := sticks.m[other]
	sticks.Unlock()
	if !first.resummed(7) {
		t.Errorf("a conversation's first compaction isn't seen: %+v", first)
	}
}

// Which compaction a conversation goes on from is told by its last
// summary, each agent's own, and stays the same as the conversation goes
// on after it.
func TestSummedOf(t *testing.T) {
	said := func(texts ...string) *Request {
		req := &Request{}
		for _, x := range texts {
			req.Messages = append(req.Messages, Message{Role: "user", Parts: []Part{{Kind: Text, Text: x}}})
		}
		return req
	}
	if got := summedOf(said("find out why the parser deadlocks")); got != 0 {
		t.Errorf("no summary: %d", got)
	}
	seen := map[uint64]string{0: "none", notSummed: "none yet"}
	for _, lead := range compactedLeads {
		one := summedOf(said(lead + "\n\nthe parser deadlocks"))
		if was, dup := seen[one]; dup && !strings.HasPrefix(was, lead) {
			t.Errorf("%.40q reads as %s", lead, was)
		}
		seen[one] = lead
		if on := summedOf(said(lead+"\n\nthe parser deadlocks", "go on", "and test it")); on != one {
			t.Errorf("%.40q: gone on, %d, was %d", lead, on, one)
		}
		if two := summedOf(said(lead + "\n\nthe lexer deadlocks")); two == one {
			t.Errorf("%.40q: another summary reads as the same", lead)
		}
		if last := summedOf(said(lead+"\n\nthe lexer deadlocks", lead+"\n\nthe parser deadlocks")); last != one {
			t.Errorf("%.40q: not told by the last one", lead)
		}
	}
}
