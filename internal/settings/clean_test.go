package settings

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCleanSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		if err := os.WriteFile(Path(), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		b, err := os.ReadFile(Path())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(`{"vision":"foo/bar","visionEffort":"low","imageGen":"foo/bar","videoGen":"foo/bar","speechToText":"foo/bar","textToSpeech":"foo/bar","imageTimeout":10,"imageResolution":"2k","fallback":["deepseek/x"],"translate":"foo/bar","translateOK":true,"translateSkills":{"foo":"yes"},"disabledModels":["*"],"theme":"broken","port":999999,"chineseUnits":"x","redact":true,"skydive":true,"otel":{"enabled":true},"searcher":"a","lang":"en","unknownFuture":123,"dock":true,"dockNever":true,"dockWindow":true,"dockSettled":true,"onTop":true,"noStats":true,"noUsageStats":true,"sessionReads":{"all":true},"gatewayConversations":true,"gatewayKeepMB":20,"claudeWarmAts":["13:00","bad"]}`)
	if err := Clean(); err != nil {
		t.Fatal(err)
	}
	first := read()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(first), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["theme"] != nil || raw["port"] != nil || raw["chineseUnits"] != nil || string(raw["lang"]) != `"en"` || string(raw["unknownFuture"]) != "123" {
		t.Fatal(first)
	}
	s, err := LoadChecked()
	if err != nil || len(s.ClaudeWarmAts) != 1 || s.ClaudeWarmAts[0] != "13:00" {
		t.Fatalf("remaining times %v, err %v", s.ClaudeWarmAts, err)
	}
	if err := Clean(); err != nil || read() != first {
		t.Fatalf("not stable: %v", err)
	}
	write(`{"redact":true,`)
	if err := Clean(); err == nil || read() != `{"redact":true,` {
		t.Fatal("invalid document overwritten or not reported")
	}
}

func TestUnknownSettingsIgnoredUntilSave(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"agentsHere":["codex"],"vision":"old","unknownFuture":"extra","dayStart":4,"trayPace":true,"gatewayKeepDays":365,"gatewayKeepMB":1024,"gatewayConversations":true,"lang":"zh"}`
	if err := os.WriteFile(Path(), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Clean(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(Path()); err != nil || string(got) != raw {
		t.Errorf("startup rewrote unknown fields: %s (%v)", got, err)
	}
	s, err := LoadChecked()
	if err != nil || s.Lang != "zh" {
		t.Fatalf("language failed to load: %v", err)
	}
	if s.RequestArchiveLocal || s.DirectContext {
		t.Fatal("old recording settings enabled request or agent content")
	}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"agentsHere", "vision", "unknownFuture", "dayStart", "trayPace", "gatewayKeepDays", "gatewayKeepMB", "gatewayConversations"} {
		if _, ok := obj[k]; ok {
			t.Errorf("saved %s", k)
		}
	}
	if string(obj["lang"]) != "\"zh\"" {
		t.Fatal("lost language")
	}
}

func TestCleanPreservesPluginOrder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"pluginPageOrder":["docs","sessions","tools","artifacts","mail"],"lang":"zh"}`
	if err := os.WriteFile(Path(), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Clean(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(Path()); err != nil || string(b) != raw {
		t.Fatalf("valid page order changed during startup: %s, %v", b, err)
	}
}

func TestOldRecordingDoesNotOverridePrivacy(t *testing.T) {
	for _, tc := range []struct {
		raw         string
		wantArchive bool
	}{
		{`{"gatewayConversations":true,"gatewayKeepDays":-1}`, false},
		{`{"gatewayConversations":true,"requestArchiveLocal":true,"hideRequestText":true}`, false},
		{`{"gatewayConversations":false,"requestArchiveLocal":true}`, true},
	} {
		s, err := Parse([]byte(tc.raw))
		if err != nil || s.RequestArchiveLocal != tc.wantArchive || s.DirectContext {
			t.Errorf("archive %v, agent context %v for %s (%v)", s.RequestArchiveLocal, s.DirectContext, tc.raw, err)
		}
	}
}
