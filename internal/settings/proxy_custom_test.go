package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProxyModes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, mode := range []string{"direct", ""} {
		if err := Save(Settings{Proxy: mode}); err != nil {
			t.Fatal(err)
		}
		if Load().Proxy != mode {
			t.Fatalf("did not save %q", mode)
		}
	}
	for _, bad := range []string{"http://127.0.0.1:7890", "127.0.0.1:7890", "@old", "socks5://user:secret@localhost:8888", "custom"} {
		if err := Save(Settings{Proxy: bad}); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error("accepted an unsupported proxy or echoed credentials")
		}
	}
	writeRaw(t, `{"theme":"dark","proxy":"http://user:secret@proxy.test","proxyCustom":"secret","pluginProxy":"direct","pluginProxyCustom":"secret","syncProxy":"secret","proxyNames":{"old":"Old"},"proxies":[{"id":"old","name":"Old","url":"secret"}],"modelProxies":{"p/m":"@old"}}`)
	s, err := LoadChecked()
	if err != nil || s.Theme != "dark" || s.Proxy != "" {
		t.Fatalf("legacy settings: %v", err)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "secret") || strings.Contains(strings.ToLower(string(b)), "prox") {
		t.Fatal("old proxy details exposed after upgrade")
	}
}
