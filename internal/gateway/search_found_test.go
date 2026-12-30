package gateway

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const deepSeekNative = `{"id":"m","type":"message","role":"assistant","model":"deepseek-flash","content":[
	{"type":"thinking","thinking":"Let me search.","signature":"sig"},
	{"type":"server_tool_use","id":"call_00_x","name":"web_search","input":{"query":"今天上海天气"},"caller":{"type":"direct"}},
	{"type":"web_search_tool_result","tool_use_id":"call_00_x","content":[
		{"type":"web_search_result","title":"上海天气预报","url":"https://www.weather.com.cn/weather/101020100.shtml","encrypted_content":"DEEPSEEK-SEALED","page_age":null},
		{"type":"web_search_result","title":"上海当前天气","url":"http://pc.weathercn.com/weather/106577/","encrypted_content":"DEEPSEEK-SEALED-2","page_age":"October 3, 2026"}]},
	{"type":"text","text":"上海今天小雨，22/17℃。"}],
	"stop_reason":"end_turn","usage":{"input_tokens":4672,"output_tokens":825,"server_tool_use":{"web_search_requests":1}}}`

func searchSandbox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	setHome(t, t.TempDir()) // no signed-in agent searches
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
}

func searchesOn(t *testing.T, proto provider.Protocol, url string) {
	hosts := searchHosts[proto]
	searchHosts[proto] = append(slices.Clone(hosts), provider.HostOf(url))
	t.Cleanup(func() { searchHosts[proto] = hosts })
}

func save(t *testing.T, ps ...provider.Provider) {
	t.Helper()
	for _, p := range ps {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Fetch(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeepSeekAdvertisesNativeSearch(t *testing.T) {
	p, err := provider.FromPreset("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	for _, proto := range []provider.Protocol{provider.Anthropic, provider.Responses} {
		if !searchesItself(p, proto) {
			t.Errorf("DeepSeek doesn't search by itself on %s", proto)
		}
	}
}
