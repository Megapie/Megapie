package provider

import "testing"

func TestPresetLinksGoDirectlyToVendor(t *testing.T) {
	for _, tc := range []struct{ id, site, keys string }{
		{"moonshot", "https://platform.kimi.ai", "https://platform.kimi.ai/console/api-keys"},
		{"moonshot-cn", "https://platform.kimi.com", "https://platform.kimi.com/console/api-keys"},
		{"kimi-code", "https://www.kimi.ai/code", "https://www.kimi.ai/code/console"},
		{"kimi-code-cn", "https://www.kimi.com/code", "https://www.kimi.com/code/console"},
	} {
		p, err := FromPreset(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Website != tc.site || p.KeysURL != tc.keys {
			t.Errorf("%s opens %s and %s", tc.id, p.Website, p.KeysURL)
		}
	}
}

func TestDirectPresetLinksAlreadySaved(t *testing.T) {
	for _, tc := range []struct{ id, extra string }{
		{"moonshot", "?aff=magpie"}, {"moonshot-cn", "?aff=magpie"}, {"kimi-code", "?aff=magpie"}, {"kimi-code-cn", "?aff=magpie"},
	} {
		p, err := FromPreset(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		saved := p
		saved.Website += tc.extra
		if tc.extra == "?aff=magpie" {
			saved.KeysURL += tc.extra
		}
		if got := normalize(saved); got.Website != p.Website || got.KeysURL != p.KeysURL {
			t.Errorf("%s has stale links %s, %s", tc.id, got.Website, got.KeysURL)
		}
		saved.Website = "https://example.org/custom"
		saved.KeysURL = "https://example.org/custom/keys"
		if got := normalize(saved); got.Website != saved.Website || got.KeysURL != saved.KeysURL {
			t.Errorf("%s changed custom links", tc.id)
		}
	}
}
