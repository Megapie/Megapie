package settings

import (
	"encoding/json"
	"testing"
)

func TestRetiredDistributionSettings(t *testing.T) {
	v := fields{}
	if err := json.Unmarshal([]byte(`{"noAutoUpdate":false,"updateSource":"github","updateEvery":60,"updateHook":"https://example.org","updateHookToken":"removed","syncProxy":"direct","requestArchive":true,"requestArchiveMB":1024,"requestArchiveMaxMB":16,"claudeRunsMost":12,"memberModel":true,"codexWarmAt":"10:00","requestArchiveLocal":true,"requestArchiveLocalMB":10240}`), &v); err != nil {
		t.Fatal(err)
	}
	var s Settings
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &s); err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	v = nil
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if v["updateSource"] != nil || v["syncProxy"] != nil || v["requestArchive"] != nil || v["requestArchiveMB"] != nil || v["requestArchiveMaxMB"] != nil || v["claudeRunsMost"] != nil || v["memberModel"] != nil || v["codexWarmAt"] != nil || string(v["requestArchiveLocal"]) != "true" || v["requestArchiveLocalMB"] != nil {
		t.Fatalf("got %d settings, want local archive only", len(v))
	}
}
