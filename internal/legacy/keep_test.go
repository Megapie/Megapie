package legacy

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestKeep(t *testing.T) {
	for _, c := range []struct{ name, was, as, now, want string }{
		{"nothing changed", `{"theme":"dark","lang":"ja","redact":true}`, `{"theme":"dark","lang":"en"}`, `{"theme":"dark","lang":"en"}`,
			`{"theme":"dark","lang":"ja","redact":true}`},
		{"a field changed, added and removed", `{"theme":"dark","port":1,"lang":"ja","redact":true}`, `{"theme":"dark","port":1,"lang":"en"}`, `{"theme":"light","lang":"en","tray":"none"}`,
			`{"theme":"light","lang":"ja","tray":"none","redact":true}`},
		{"a default magpie didn't write", `{"redact":true}`, `{"textSize":100}`, `{"textSize":100,"theme":"dark"}`,
			`{"theme":"dark","redact":true}`},
		{"a field magpie means otherwise, set here", `{"lang":"ja"}`, `{"lang":"en"}`, `{"lang":"zh"}`, `{"lang":"zh"}`},
		{"rows", `{"providers":[{"id":"a","patience":9,"name":"A"},{"id":"relay","key":"k"},{"id":"b","restCap":1}]}`,
			`{"providers":[{"id":"a","name":"A"},{"id":"b"}]}`,
			`{"providers":[{"id":"c"},{"id":"a","name":"A2"}]}`,
			`{"providers":[{"id":"c"},{"id":"a","patience":9,"name":"A2"},{"id":"relay","key":"k"}]}`},
		{"rows that have no name are one value", `{"rules":[{"x":1,"y":2}]}`, `{"rules":[{"x":1}]}`, `{"rules":[{"x":3}]}`, `{"rules":[{"x":3}]}`},
		{"a list at the top, and a long number", `[{"id":"k","redact":"on","used":12345678901234567890}]`, `[{"id":"k","used":12345678901234567890}]`, `[{"id":"k","name":"n","used":12345678901234567890}]`,
			`[{"id":"k","redact":"on","name":"n","used":12345678901234567890}]`},
	} {
		got, err := Keep([]byte(c.was), []byte(c.as), []byte(c.now))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var g, w any
		if err := json.Unmarshal(got, &g); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if err := json.Unmarshal([]byte(c.want), &w); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: wrote %s, want %s", c.name, got, c.want)
		}
	}
	if _, err := Keep([]byte(`{"a":`), []byte(`{}`), []byte(`{}`)); err == nil {
		t.Error("a file that doesn't parse was written over")
	}
}
