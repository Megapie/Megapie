package provider

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

// TestAccountSettingsKept: what the user sets on a signed-in account's
// provider is written by Save and read back by Find, every setting alike.
// Save and withPicks kept two lists, and a setting on one alone was lost
// (#4738: `magpie provider set codex additional-tools=on` was on neither,
// so the setting seemed taken and nothing changed; an account's extraBody
// and reply headers were read back but never written; its rests were
// written but never read back, so the next Save cleared them).
func TestAccountSettingsKept(t *testing.T) {
	signIn(t)
	for _, id := range []string{"codex", "copilot"} {
		p, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		q := *p
		q.ExtraBody = ExtraBody{"service_tier": json.RawMessage(`"priority"`)}
		q.ReplyHeaders = []string{"X-Trace-Id"}
		q.LimitRestOff = true
		q.FirstToken = 45
		if err := Save(q); err != nil {
			t.Fatal(err)
		}
		got, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Account == nil {
			t.Fatalf("%s: no longer the signed-in account: %+v", id, got)
		}
		if !maps.EqualFunc(got.ExtraBody, q.ExtraBody, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
			t.Errorf("%s: extraBody %v, want %v", id, got.ExtraBody, q.ExtraBody)
		}
		if !slices.Equal(got.ReplyHeaders, q.ReplyHeaders) {
			t.Errorf("%s: reply headers %v, want %v", id, got.ReplyHeaders, q.ReplyHeaders)
		}
		if !got.LimitRestOff || got.FirstToken != 45 {
			t.Errorf("%s: rests %v, first token %d", id, got.LimitRestOff, got.FirstToken)
		}
		// the third choice (RateRestOff): saved and read back too
		if q, err = got.WithLimitRests(LimitRestQuota); err != nil {
			t.Fatal(err)
		}
		if err := Save(q); err != nil {
			t.Fatal(err)
		}
		if got, _ = Find(id); got.LimitRests() != LimitRestQuota {
			t.Errorf("%s: rests %s, want %s", id, got.LimitRests(), LimitRestQuota)
		}
		// set back, each is the default again
		r := *got
		r.ExtraBody, r.ReplyHeaders = nil, nil
		r.LimitRestOff, r.RateRestOff, r.FirstToken = false, false, 0
		if err := Save(r); err != nil {
			t.Fatal(err)
		}
		if got, _ := Find(id); len(got.ExtraBody) > 0 || len(got.ReplyHeaders) > 0 || got.LimitRests() != LimitRestBoth || got.FirstToken != 0 {
			t.Errorf("%s: left after clearing: %+v", id, got)
		}
	}
}
