package gui

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRemovedJSRoutingsAbsent(t *testing.T) {
	sandboxHome(t)
	for name, v := range map[string]any{"state": state(), "groups": groupsState(), "plugins": pluginsState(context.Background(), nil)} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(name, err)
		}
		var got struct {
			JSRoutings *[]json.RawMessage `json:"jsRoutings"`
		}
		if err := json.Unmarshal(b, &got); err != nil || got.JSRoutings != nil {
			t.Errorf("%s exposes jsRoutings (%v): %.300s", name, err, b)
		}
	}
}
