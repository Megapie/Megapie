package provider

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/lazyre"
)

var removedRelayPresets = []string{"yylx", "aigocode", "packyapi", "aihubmix", "302ai", "cherryin", "pipellm"}

// RemovedRelay says whether a provider added from the preset id isn't taken:
// the preset is gone, and the provider with it.
func RemovedRelay(id string) bool {
	return id != "" && slices.Contains(removedRelayPresets, id)
}

func (f *file) dropRemovedRelays() {
	n := 0
	for i := range f.Providers {
		if RemovedRelay(f.Providers[i].Preset) {
			continue
		}
		if n != i {
			f.Providers[n] = f.Providers[i]
		}
		n++
	}
	f.droppedRelays = n != len(f.Providers)
	clear(f.Providers[n:])
	f.Providers = f.Providers[:n]
}

// Other saved partners keep their regional endpoints from the local cache.
var savedPresets = sync.OnceValue(func() map[string]PresetDef {
	return readLegacyPresets(filepath.Join(appdir.Cache(), "partners.json"))
})

func readLegacyPresets(path string) map[string]PresetDef {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var cache struct {
		Seen map[string]PresetDef `json:"seen"`
	}
	if err == nil {
		err = json.Unmarshal(b, &cache)
	}
	if err != nil {
		log.Printf("legacy provider presets: %v", err)
		return nil
	}
	where := chinaZone(cmp.Or(LocalZone(), systemZoneName()))
	for id, p := range cache.Seen {
		if p.ID != id || !legacyValid(p) {
			delete(cache.Seen, id)
			continue
		}
		cache.Seen[id] = legacyDefaults(p, where)
	}
	return cache.Seen
}

var testPresets atomic.Pointer[map[string]PresetDef]

func legacyCatalog() map[string]PresetDef {
	if m := testPresets.Load(); m != nil {
		return *m
	}
	return savedPresets()
}

func legacyPreset(id string) *PresetDef {
	if id != "" {
		if p, ok := legacyCatalog()[id]; ok {
			return &p
		}
	}
	return nil
}

func LegacyPresets() []PresetDef {
	var out []PresetDef
	for _, p := range legacyCatalog() {
		out = append(out, p)
	}
	return out
}

func LegacyPresetsForTest(ps ...PresetDef) func() {
	m := make(map[string]PresetDef)
	for _, p := range ps {
		p.Kind = KindRelay
		m[p.ID] = p
	}
	old := testPresets.Swap(&m)
	return func() { testPresets.Store(old) }
}

var legacyID = lazyre.New(`^[a-z0-9][a-z0-9-]{1,40}$`)

func legacyValid(p PresetDef) bool {
	if RemovedRelay(p.ID) || !legacyID.MatchString(p.ID) || builtinPreset(p.ID) != nil || strings.TrimSpace(p.Name) == "" {
		return false
	}
	if p.Chat == "" && p.Responses == "" && p.Anthropic == "" && len(p.Regions) == 0 {
		return false
	}
	urls := []string{p.Chat, p.Responses, p.Anthropic, p.Website, p.KeysURL}
	for _, r := range p.Regions {
		if r.Chat == "" && r.Responses == "" && r.Anthropic == "" {
			return false
		}
		urls = append(urls, r.Chat, r.Responses, r.Anthropic, r.KeysURL, r.Website)
	}
	for _, raw := range urls {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return false
		}
	}
	return true
}

func legacyDefaults(p PresetDef, where int) PresetDef {
	p.Kind = KindRelay
	p.Decide, p.NoKey, p.Hosts = "", false, false
	p.Endpoint, p.EndpointHint, p.EndpointNeeded = "", "", ""
	for i := range p.Regions {
		p.Regions[i].Decide = ""
	}
	p.SplitAccounts = slices.ContainsFunc(p.Regions, func(r Region) bool { return placeOf(r) == "china" }) &&
		slices.ContainsFunc(p.Regions, func(r Region) bool { return placeOf(r) == "global" })
	if p.Chat == "" && p.Responses == "" && p.Anthropic == "" {
		// the first region is the default, as a built-in preset's is,
		// unless it is China's or Global's and the user is in the
		// other (homeRegion): its key page, site and catalog with it
		r := p.Regions[homeRegion(p.Regions, where)]
		p.Chat, p.Responses, p.Anthropic = r.Chat, r.Responses, r.Anthropic
		p.KeysURL, p.Website, p.Catalog = cmp.Or(r.KeysURL, p.KeysURL), cmp.Or(r.Website, p.Website), cmp.Or(r.Catalog, p.Catalog)
		if r.Website != "" {
			p.SiteHost = r.SiteHost
		}
	}
	if !strings.HasPrefix(p.Icon, "file:") || IconFile(strings.TrimPrefix(p.Icon, "file:")) == "" {
		p.Icon = "generic"
	}
	return p
}

// homeRegion supplies the default for an older preset without an endpoint: the
// first, unless the first is China's or Global's and the other is listed
// too, when it is the one where the user is (inChina, from this
// computer's time zone). Unknown (0) keeps the first. Kimi Code lists
// China first, and a user abroad started at a plan that isn't theirs.
// Only a region named for China or Global counts: "Pay as you go ·
// China" is another plan, and "Auto" or "Direct" no place.
func homeRegion(rs []Region, inChina int) int {
	if len(rs) < 2 || inChina == 0 {
		return 0
	}
	first := placeOf(rs[0])
	if first == "" {
		return 0
	}
	want := "global"
	if inChina > 0 {
		want = "china"
	}
	if first == want {
		return 0
	}
	if i := slices.IndexFunc(rs, func(r Region) bool { return placeOf(r) == want }); i > 0 {
		return i
	}
	return 0
}

// placeOf says whether a region is China's ("china"), Global's ("global")
// or neither (""), by its id or its name.
func placeOf(r Region) string {
	id, name := strings.ToLower(r.ID), strings.ToLower(strings.TrimSpace(r.Name))
	switch {
	case id == "cn" || id == "china" || name == "china" || name == "china mainland" || name == "mainland china":
		return "china"
	case id == "global" || id == "intl" || name == "global" || name == "international":
		return "global"
	}
	return ""
}

// chinaZone reads a time zone's name: an IANA name, or Windows' own,
// whose China Standard Time is Beijing's (Hong Kong's too, which Windows
// doesn't tell apart). Hong Kong, Macau and Taipei have zones of their
// own, so they are abroad.
func chinaZone(name string) int {
	switch name {
	case "":
		return 0
	case "Asia/Shanghai", "Asia/Urumqi", "Asia/Chongqing", "Asia/Chungking", "Asia/Harbin", "Asia/Kashgar", "PRC", "China Standard Time":
		return 1
	}
	return -1
}
