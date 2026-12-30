package settings

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestUsagePreferencesUpgrade(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ raw, want string }{
		{`{"currency":"provider","totalCurrency":"cny","trayCurrency":"usd","quotaEvery":5,"trayUsageEvery":10,"timeZone":"Asia/Tokyo","inUncached":true,"trayAnthropicMark":true,"quotaReads":"asked","claudeReads":"asked","cardHide":["pace"],"cardColumns":3}`, "cny"},
		{`{"currency":"provider","trayCurrency":"cny"}`, "usd"},
		{`{"currency":"usd","totalCurrency":"cny","trayCurrency":"cny"}`, "usd"},
		{`{"currency":"cny","totalCurrency":"usd","trayCurrency":"usd"}`, "cny"},
	} {
		if err := os.WriteFile(Path(), []byte(c.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err := LoadChecked(); err != nil || s.Currency != c.want {
			t.Fatalf("on load: currency %q, want %q (%v)", s.Currency, c.want, err)
		}
		if err := Clean(); err != nil {
			t.Fatal(err)
		}
		s := Load()
		if s.Currency != c.want || Ref().Currency != c.want {
			t.Errorf("after clean: currency %q, want %q", s.Currency, c.want)
		}
		if err := Save(s); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(Path())
		if err != nil {
			t.Fatal(err)
		}
		var saved, before map[string]any
		if err := json.Unmarshal(b, &saved); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(c.raw), &before); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"totalCurrency", "trayCurrency", "quotaEvery", "trayUsageEvery", "timeZone", "inUncached", "trayAnthropicMark"} {
			if saved[key] != nil {
				t.Errorf("saved obsolete %s", key)
			}
		}
		for _, key := range []string{"quotaReads", "claudeReads", "cardHide", "cardColumns"} {
			if !reflect.DeepEqual(saved[key], before[key]) {
				t.Errorf("changed %s: %v", key, saved[key])
			}
		}
	}
	if Save(Settings{Currency: "provider"}) == nil {
		t.Fatal("accepted obsolete currency")
	}
}
