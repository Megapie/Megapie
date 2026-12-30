// Package codexcat renders models the way Codex describes them: the entries
// of its models.json, for `model_catalog_json` and for the model list magpie
// hands Codex in place of the ChatGPT backend's.
package codexcat

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"github.com/yetone/magpie/internal/legacy"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/settings"
)

// Codex CLI 0.180.0, Apache-2.0, models-manager/prompt.md (BASE_INSTRUCTIONS).
// Empty base_instructions disables the client default for a custom catalog.
//
//go:embed codex_prompt.md
var Prompt string

// DefaultEffort picks the middle of the road: "medium" or "high" when
// offered, else whatever the list starts with.
func DefaultEffort(e []string) string {
	for _, want := range []string{"medium", "high"} {
		if slices.Contains(e, want) {
			return want
		}
	}
	return e[0]
}

// NewSessionEffort is the effort a new Codex session starts at, as the
// top of this machine's Codex config.toml says it (model_reasoning_effort,
// magpie's "New sessions" effort, or the one Codex's own picker last
// saved); "" when it is unset or the config can't be read.
func NewSessionEffort() string {
	v, _ := edit.GetTOMLTop(filepath.Join(catalog.CodexHome(), "config.toml"), "model_reasoning_effort")
	return v
}

// ModelDefault is the default_reasoning_level of a model of these levels
// with chosen set for new sessions: chosen when the model takes it, else
// the level of its own nearest chosen (catalog.NearestEffort: by
// strength, a tie going up — xhigh on a model of high and max is max), the
// one the gateway would send it at anyway. Codex takes a model's default
// when it is switched to: the CLI's /model offers it first and saves it as
// the effort, and the Codex app keeps the current effort only for a model
// that lists it. With the middle of the road there, a session started at
// xhigh dropped to medium on a switch to a routing group (Creat.wu on
// Discord). Nothing chosen, or nothing near it, keeps DefaultEffort.
func ModelDefault(levels []string, chosen string) string {
	if chosen != "" {
		if n := catalog.NearestEffort(chosen, levels); slices.Contains(levels, n) {
			return n
		}
	}
	return DefaultEffort(levels)
}

// TakesEffort is the effort Codex takes for the model id when none is set:
// the default_reasoning_level of the entry it reads for it. Codex's own
// model and a ChatGPT account's (codex/) keep their entry from Codex's
// models_cache.json, so it is that entry's (gpt-6.1-sol: low); one of
// magpie's other models takes the one Entries writes. "" when the model
// has no levels, or Codex's entry names none.
func TakesEffort(ms []catalog.Model, id string) string {
	e := catalog.Efforts(ms, id)
	if len(e) == 0 {
		return ""
	}
	slug := strings.TrimPrefix(id, "codex/")
	if entry := cachedModels().entries[slug]; entry != nil {
		d, _ := entry["default_reasoning_level"].(string)
		return d
	}
	return DefaultEffort(e)
}

type modelIndex struct {
	version string
	order   []string
	entries map[string]map[string]any
}

func cachedModels() modelIndex {
	index, _ := filememo.Read("codex cached models", catalog.CodexModelsCache(), func(b []byte) (modelIndex, error) {
		var cache struct {
			ETag    string           `json:"etag"`
			Version any              `json:"client_version"`
			Models  []map[string]any `json:"models"`
		}
		if err := json.Unmarshal(b, &cache); err != nil {
			return modelIndex{}, err
		}
		var index modelIndex
		index.version, _ = cache.Version.(string)
		index.entries = make(map[string]map[string]any, len(cache.Models))
		for _, m := range cache.Models {
			slug, _ := m["slug"].(string)
			desc, _ := m["description"].(string)
			if slug == "" || catalog.MagpieAdded(cache.ETag, slug, desc) {
				continue
			}
			if index.entries[slug] == nil {
				index.order = append(index.order, slug)
			}
			index.entries[slug] = m
		}
		return index, nil
	})
	return index
}

// CacheEntries gives the gateway its own top-level fields for ranking,
// visibility, limits and filtering. Nested values are read-only.
func CacheEntries() []any {
	index := cachedModels()
	out := make([]any, 0, len(index.order))
	for _, slug := range index.order {
		out = append(out, maps.Clone(index.entries[slug]))
	}
	return out
}

// CachedModel reports whether Codex's own list includes slug. Only a
// nonempty list has a client version that can rule out an unlisted model.
func CachedModel(slug string) (listed bool, version string) {
	index := cachedModels()
	if len(index.entries) == 0 {
		return false, ""
	}
	_, listed = index.entries[slug]
	return listed, index.version
}

// Reader is the Codex instance that consumes a list. An empty effort
// leaves each model on its own default.
type Reader struct {
	Effort string
	Audio  bool
}

type List struct {
	Models []any `json:"models"`
}

func (r Reader) List(ms []catalog.Model, used []string) List {
	entries := r.Entries(ms, 0)
	Order{Used: used, Own: OwnIn(ms)}.Fit(entries)
	return List{Models: entries}
}

func Local() Reader {
	return Reader{Effort: NewSessionEffort(), Audio: ReadersAudio()}
}

func Catalog(ms []catalog.Model) []byte {
	b, _ := json.Marshal(Local().List(ms, nil))
	return b
}

// ChatGPTOwn reports whether slug is a ChatGPT account's own model in
// magpie's list for Codex (codex/<slug>): Codex's own GPT models, for a
// Codex that reaches them through magpie, which Order.Fit keeps in the first
// AppList.
func ChatGPTOwn(slug string) bool { return strings.HasPrefix(slug, "codex/") }

// OwnSlug is the slug of Codex's own model m is, when a ChatGPT account
// serves it: one magpie holds (codex/<slug>), or one another magpie holds,
// whose entry for its own Codex names it codex/<slug> (office/codex/<slug>,
// provider.codexEntries). Such a model is given Codex's own entry for the
// slug where this computer's Codex has one, as a ChatGPT account here is,
// and is one of Codex's own models where the Codex app reads them (Order.Fit).
func OwnSlug(m catalog.Model) (string, bool) {
	if slug, ok := strings.CutPrefix(m.ID, "codex/"); ok {
		return slug, true
	}
	if len(m.Codex) == 0 {
		return "", false
	}
	var e struct {
		Slug string `json:"slug"`
	}
	if json.Unmarshal(m.Codex, &e) != nil {
		return "", false
	}
	slug, ok := strings.CutPrefix(e.Slug, "codex/")
	if !ok || slug == "" || !strings.HasSuffix(m.ID, "/"+e.Slug) {
		return "", false
	}
	return slug, true
}

// OwnIn is ChatGPTOwn for ms: a slug of theirs that is Codex's own model
// (OwnSlug), another magpie's ChatGPT account's too.
func OwnIn(ms []catalog.Model) func(slug string) bool {
	remote := map[string]bool{}
	for _, m := range ms {
		if _, ok := OwnSlug(m); ok {
			remote[m.ID] = true
		}
	}
	return func(slug string) bool { return ChatGPTOwn(slug) || remote[slug] }
}

// level, tier and model are an entry of models.json as Entries writes it.
type level struct {
	Effort      string `json:"effort"`
	Description string `json:"description"`
}
type tier struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}
type model struct {
	Slug          string  `json:"slug"`
	DisplayName   string  `json:"display_name"`
	Description   string  `json:"description"`
	Instructions  string  `json:"base_instructions"`
	DefaultEffort *string `json:"default_reasoning_level"`
	Efforts       []level `json:"supported_reasoning_levels"`
	Shell         string  `json:"shell_type"`
	Visibility    string  `json:"visibility"`
	InAPI         bool    `json:"supported_in_api"`
	Priority      int     `json:"priority"`
	Verbosity     bool    `json:"support_verbosity"`
	DefVerbosity  *string `json:"default_verbosity"`
	ApplyPatch    string  `json:"apply_patch_tool_type"`
	Truncation    struct {
		Mode  string `json:"mode"`
		Limit int    `json:"limit"`
	} `json:"truncation_policy"`
	Tools      []string `json:"experimental_supported_tools"`
	Modalities []string `json:"input_modalities"`
	// the model's whole window, which Codex shows (95% of it) as the
	// context the conversation has
	Context *int `json:"context_window,omitempty"`
	// the share of the window Codex counts as the conversation's room, as
	// every entry of its own catalog says (95): an entry without it left
	// a newer Codex with no limit to compact against, so a long
	// conversation ran into the vendor's "too long" (codealc on X)
	EffectivePct int `json:"effective_context_window_percent"`
	// where Codex compacts the conversation when that is before the
	// window: the threshold set on the model or its provider, else
	// Long conversations' (settings.Working). Codex compacts at the
	// lesser of this and 90% of Context, and a
	// model_auto_compact_token_limit the user put in config.toml comes
	// before it. Until 10-30 the threshold went in Context, so a 1M
	// model showed 258K in Codex (01huadalang on Discord).
	AutoCompact *int   `json:"auto_compact_token_limit,omitempty"`
	Tiers       []tier `json:"service_tiers"`
	// Older app-server clients, including Lody's Codex adapter, read the
	// legacy speed names instead of service_tiers (#7104, p1ac4).
	SpeedTiers []string `json:"additional_speed_tiers,omitempty"`
	// Without the search, Codex puts every MCP tool's schema (a
	// ChatGPT sign-in's apps' among them) in every request, 190K
	// tokens before the first word (#258); with it, they are named in
	// tool_search's description and handed over when searched for,
	// as Codex does for its own models. Magpie serves the search to
	// any model as a function (gateway/toolsearch.go).
	SearchTool bool `json:"supports_search_tool"`
	// Required from Codex 0.147 (#298: without it the whole catalog
	// fails to load); later Codex ask for parallel calls whatever it
	// says, so it says what they do.
	Parallel bool `json:"supports_parallel_tool_calls"`
	// Codex before 0.145 requires this field even on models without reasoning (#1450).
	Summaries bool `json:"supports_reasoning_summaries"`
}

// AudioFrom is the first Codex whose input_modalities takes "audio":
// InputModality::Audio (codex-rs protocol/src/openai_models.rs, added in
// openai/codex#33982, 56395bddaf; first released in rust-v0.145.0, while
// rust-v0.144.6 has Text and Image alone).
const AudioFrom = "0.145.0"

// TakesAudio says a Codex of version v ("0.177.3", "0.177.0-alpha.2.1")
// knows "audio" as an input kind: at or after AudioFrom. One of no known
// version, or a pre-release of AudioFrom itself, does not: a kind Codex
// doesn't know fails its whole config, every model's ("unknown variant
// `pdf`, expected one of `text`, `image`, `audio`" in Codex 0.177.3,
// 慕慕珍珍 on Discord), so the word is written only where it is known to
// be read.
func TakesAudio(v string) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	num, pre, _ := strings.Cut(v, "-")
	xs, ys := strings.Split(num, "."), strings.Split(AudioFrom, ".")
	if len(xs) < 3 {
		return false
	}
	for i := range 3 {
		x, err := strconv.Atoi(xs[i])
		if err != nil {
			return false
		}
		y, _ := strconv.Atoi(ys[i])
		if x != y {
			return x > y
		}
	}
	return pre == ""
}

// ReadersTakeAudio says whether every Codex that reads the catalogs magpie
// writes on this machine (the CLI, the app's, the editor extensions') is
// known to take "audio" (TakesAudio); set by agent. nil says none is.
var ReadersTakeAudio func() bool

// ReadersAudio is ReadersTakeAudio's answer, false when it is nil.
func ReadersAudio() bool { return ReadersTakeAudio != nil && ReadersTakeAudio() }

// codexKind says k is an input kind Codex's InputModality has, audio
// from AudioFrom on; never pdf or video, which models.dev lists too.
func codexKind(k string, audio bool) bool {
	return k == "text" || k == "image" || k == "audio" && audio
}

// inputKinds are the input_modalities of the entry magpie makes for m:
// text, image when it takes images (Images, the user's say included), and
// audio when its source lists it (InputModalities: models.dev's
// ["text","image","audio","pdf"] for gpt-6.3-astra) and the Codex reading
// the entry knows the word (audio). A routing group's are its members',
// as its images are: the gateway sends a sound only to a member that
// takes one (takesAudio there).
func inputKinds(m catalog.Model, audio bool) []string {
	in := []string{"text"}
	if m.Images {
		in = append(in, "image")
	}
	if audio && slices.Contains(m.InputModalities, "audio") {
		in = append(in, "audio")
	}
	return in
}

// Entries builds the rows to append after an existing native list.
func (r Reader) Entries(ms []catalog.Model, after int) []any {
	if len(ms) == 0 {
		return []any{}
	}
	own := cachedModels().entries
	work := settings.Load().ForAgent("codex")
	entries := make([]any, 0, len(ms))
	effort, audio := r.Effort, r.Audio
	for i, m := range ms {
		priority := after + i + 1
		// magpie's own entry for m, which an entry of Codex's or a
		// vendor's takes a field from where it lacks one Codex needs
		made := func() *model { return madeEntry(own, m, priority, work, effort, audio) }
		if slug, ok := OwnSlug(m); ok && own[slug] != nil {
			e := ownEntry(maps.Clone(own[slug]), m.ID, shownName(m), priority)
			// the window as magpie resolves it — the one the user set,
			// else the account's list's — not the cache's, which is what
			// magpie last handed Codex (#674)
			Window(e, m.Context, 0)
			// and where the user has Codex compact it, at the percent
			// picked for Codex, as the entries magpie makes say it: the
			// threshold set on the model or its provider, else the Compact
			// at picked for Codex, which holds on Codex's own models too;
			// under magpie's default another magpie's model keeps the
			// limit that magpie gave it, as listedEntry keeps it.
			// hxy920830 on X: a Remote magpie's codex/gpt-6.2-astra, 872K
			// window, took this branch from the local Codex's cache and
			// lost both the remote's 272K and the local 272K picked, so
			// Codex ran it toward 90% of 872K
			at := cmp.Or(m.Compact, work.CompactTyped())
			if at == 0 && !strings.HasPrefix(m.ID, "codex/") {
				at = listedLimit(m.Codex)
			}
			Compacts(e, settings.AtPercent(at, work.CompactPercent("codex")), true)
			complete(e, made)
			entries = append(entries, e)
			continue
		}
		if e, ok := listedEntry(m, priority, work, effort, audio); ok {
			complete(e, made)
			entries = append(entries, e)
			continue
		}
		entries = append(entries, made())
	}
	return entries
}

// madeEntry is the entry magpie makes for m, at priority, where neither
// Codex's own cache nor m's vendor gives one: the model as magpie knows it,
// with every field Codex requires.
func madeEntry(own map[string]map[string]any, m catalog.Model, priority int, work settings.Settings, effort string, audio bool) *model {
	description := cmp.Or(m.Note, m.Name)
	if !m.Images && !strings.HasPrefix(m.ID, "group/") && !strings.HasPrefix(m.ID, "auto/") {
		description += " (text only: Accepts images is in its provider's Model settings in MegaPie)"
	}
	e := model{
		Slug: m.ID, DisplayName: shownName(m), Description: description + " via MegaPie",
		Instructions: Prompt, Efforts: []level{},
		Shell: "unified_exec", Visibility: "list", InAPI: true, Priority: priority,
		ApplyPatch: "freeform", Tools: []string{}, Modalities: inputKinds(m, audio),
		Tiers: []tier{}, SearchTool: true, Parallel: true,
		EffectivePct: effectivePct,
	}
	// Fast mode: a ChatGPT account's GPT model Codex has no entry for,
	// or a group one is in, gets the tier Codex's own catalog gives its
	// GPT models
	if slug, ok := strings.CutPrefix(m.ID, "codex/"); m.Fast || ok && strings.HasPrefix(slug, "gpt-") {
		e.Tiers = withTiers(own, append(e.Tiers, fastTier), m.Tiers)
	} else if m.OwnTier && (len(m.Tiers) == 0 || len(ownTiers(own, m)) > 0) {
		e.Tiers = withTiers(own, ownTiers(own, m), m.Tiers)
	} else if len(m.Tiers) > 0 {
		// another magpie's model: the tiers it offers its own Codex
		// (#1234)
		e.Tiers = namedTiers(own, m.Tiers)
	}
	if slices.ContainsFunc(e.Tiers, func(t tier) bool { return t.ID == "priority" }) {
		e.SpeedTiers = []string{"fast"}
	}
	if c := m.Context; c > 0 {
		// the model's or its provider's threshold, else the one for
		// every model (#876), which by default holds an OpenAI model
		// to the window Codex's own catalog does (Working: GPT-6.1
		// Terra's 500K, @flower__daisy on X); one at or above c is
		// its whole window.
		// A DeepSeek model too, though DeepSeek's own Codex setup
		// compacts at none of its 1M: magpie's 272K came of a
		// DeepSeek report (e950eb080: turns of ~550K waited 70-90s
		// for a first token), and Full window or the model's own
		// Compact at gives it the whole window
		w := Working(work, m.ID, c)
		if m.Compact > 0 {
			w = min(c, m.Compact)
		}
		e.Context = &c
		// at the percent of that window the user picked for Codex
		// (AgentCompactPcts), the whole window's under Full window:
		// Codex has no percent of its own, only this limit in tokens
		if p := work.CompactPercent("codex"); p > 0 && p < 100 {
			w = settings.AtPercent(w, p)
		}
		if w < c {
			e.AutoCompact = &w
		}
	} else if w := cmp.Or(m.Compact, unknownWorking(work, m.ID)); w > 0 {
		// a window magpie doesn't know (a relay listing none, a
		// model models.dev lacks): Codex compacts at no point on an
		// entry with neither a window nor a limit, and after the
		// vendor's "too long" it only errors again until a manual
		// /compact (jiangguochao666 on X). The threshold alone is
		// one Codex compacts at (ModelInfo::auto_compact_token_limit)
		w = settings.AtPercent(w, work.CompactPercent("codex"))
		e.AutoCompact = &w
	}
	e.Truncation.Mode, e.Truncation.Limit = "tokens", 10000
	for _, ef := range m.Efforts {
		e.Efforts = append(e.Efforts, level{Effort: ef, Description: effortLabel(ef)})
	}
	if len(m.Efforts) > 0 {
		d := ModelDefault(m.Efforts, effort)
		e.DefaultEffort = &d
		e.Summaries = true
	}
	return &e
}

// openAIModel reports whether id (provider/model, a relay's dated or
// renamed one) names an OpenAI model: a GPT, an o-series one, a Codex one.
func openAIModel(id string) bool {
	slug := strings.ToLower(id[strings.LastIndex(id, "/")+1:])
	return gptModel.MatchString(slug) || strings.Contains(slug, "gpt-") || strings.Contains(slug, "codex")
}

// WithBareSlugs keeps a running app-server's model names valid when
// a ChatGPT account resumes and Codex goes back to its bare slugs
// (#3843). Append after Fit so aliases never displace a visible model.
func (l List) WithBareSlugs() List {
	have := make(map[string]bool, len(l.Models))
	for _, e := range l.Models {
		have[rankOf(e, 0).slug] = true
	}
	for _, e := range l.Models {
		r := rankOf(e, 0)
		bare, ok := strings.CutPrefix(r.slug, "codex/")
		if !ok || bare == "" || have[bare] || r.hidden {
			continue
		}
		n := len(l.Models) + 1
		switch item := e.(type) {
		case *model:
			twin := *item
			twin.Slug, twin.Visibility, twin.Priority = bare, "hide", n
			l.Models = append(l.Models, &twin)
		case map[string]any:
			twin := maps.Clone(item)
			twin["slug"], twin["visibility"], twin["priority"] = bare, "hide", n
			l.Models = append(l.Models, twin)
		}
		have[bare] = true
	}
	return l
}

// ownSlug is the slug of Codex's own entry for a model a provider the user
// added by its address serves: openai/GPT-6-sol-2026-05-01 is gpt-6-sol.
func ownSlug(id string) string {
	slug := strings.ToLower(id)
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		slug = slug[i+1:]
	}
	return catalog.TrimDated(slug)
}

// OwnOffers reports whether Codex's own entry for the model a provider the
// user added by its address serves (ownSlug) lists tier, as ownTiers offers
// Codex that tier on it: a routing group may send the model at it too
// (KoiLx0 on X: Ultrafast on a relay of OpenAI's models). Read through
// filememo, as a list asks it of every model.
func OwnOffers(id, tier string) bool {
	tiers, _ := filememo.Read("codex own tiers", catalog.CodexModelsCache(), parseOwnTiers)
	return slices.Contains(tiers[ownSlug(id)], tier)
}

// parseOwnTiers is each of Codex's own entries' service tier ids, by slug;
// one magpie added to the cache is not Codex's own.
func parseOwnTiers(b []byte) (map[string][]string, error) {
	var cache struct {
		ETag   string `json:"etag"`
		Models []struct {
			Slug        string `json:"slug"`
			Description string `json:"description"`
			Tiers       []struct {
				ID string `json:"id"`
			} `json:"service_tiers"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &cache); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, m := range cache.Models {
		if m.Slug == "" || catalog.MagpieAdded(cache.ETag, m.Slug, m.Description) {
			continue
		}
		for _, t := range m.Tiers {
			if t.ID != "" {
				out[m.Slug] = append(out[m.Slug], t.ID)
			}
		}
	}
	return out, nil
}

// gptModel is an OpenAI model's id, as a relay may serve it: gpt-6-sol, o4.
var gptModel = lazyre.New(`^(gpt-|o\d)`)

// ownTiers are the service tiers Codex's own entry gives the model a
// provider the user added by its address serves (openai/gpt-6-sol on a
// relay, a dated snapshot), Ultrafast among them where the entry has it;
// Fast on another GPT model; none on any other.
func ownTiers(own map[string]map[string]any, m catalog.Model) []tier {
	slug := ownSlug(m.ID)
	if raw, ok := own[slug]["service_tiers"].([]any); ok {
		var ts []tier
		for _, r := range raw {
			t, _ := r.(map[string]any)
			id, _ := t["id"].(string)
			if id == "" {
				continue
			}
			name, _ := t["name"].(string)
			desc, _ := t["description"].(string)
			ts = append(ts, tier{ID: id, Name: name, Description: desc})
		}
		if len(ts) > 0 {
			return ts
		}
	}
	if gptModel.MatchString(slug) {
		return []tier{{ID: "priority", Name: "Fast", Description: "1.5x speed, increased usage"}}
	}
	return []tier{}
}

// fastTier is Fast as Codex's own catalog writes it on its GPT models.
var fastTier = tier{ID: "priority", Name: "Fast", Description: "1.5x speed, increased usage"}

// namedTiers are the tiers ids name, each as Codex's own catalog writes it
// on any of its models, else by its id: Fast's "priority" as Codex names
// it, "ultrafast" as Ultrafast.
func namedTiers(own map[string]map[string]any, ids []string) []tier {
	ts := []tier{}
	for _, id := range ids {
		t := tier{ID: id, Name: id}
		switch id {
		case fastTier.ID:
			t = fastTier
		case "ultrafast":
			// as magpie names it, where Codex's own catalog doesn't
			t.Name = "Ultrafast"
		}
	found:
		for _, slug := range slices.Sorted(maps.Keys(own)) {
			raw, _ := own[slug]["service_tiers"].([]any)
			for _, r := range raw {
				o, _ := r.(map[string]any)
				if o["id"] == id {
					t.Name, _ = o["name"].(string)
					t.Description, _ = o["description"].(string)
					t.Name = cmp.Or(t.Name, id)
					break found
				}
			}
		}
		ts = append(ts, t)
	}
	return ts
}

// withTiers is ts with each tier of ids it lacks after them, named as
// namedTiers names it: Ultrafast where the provider's account or key
// offers it (provider.CodexTiers), beside the Fast these entries take from
// Codex's own catalog, which a magpie with no Codex beside it (Docker)
// hasn't got (OoopsHh on X).
func withTiers(own map[string]map[string]any, ts []tier, ids []string) []tier {
	for _, id := range ids {
		if !slices.ContainsFunc(ts, func(t tier) bool { return t.ID == id }) {
			ts = append(ts, namedTiers(own, []string{id})...)
		}
	}
	return ts
}

// ServiceTiers are the service tiers Entries offers Codex on each of ms,
// by id, where it offers any: what this magpie's list tells another magpie
// that has it as its provider, so that one's Codex is offered them too
// (#1234).
func ServiceTiers(ms []catalog.Model) map[string][]tier {
	out := map[string][]tier{}
	for _, e := range Local().Entries(ms, 0) {
		switch e := e.(type) {
		case *model:
			if len(e.Tiers) > 0 {
				out[e.Slug] = e.Tiers
			}
		case map[string]any:
			slug, _ := e["slug"].(string)
			raw, _ := e["service_tiers"].([]any)
			var ts []tier
			for _, r := range raw {
				o, _ := r.(map[string]any)
				id, _ := o["id"].(string)
				if id == "" {
					continue
				}
				name, _ := o["name"].(string)
				desc, _ := o["description"].(string)
				ts = append(ts, tier{ID: id, Name: name, Description: desc})
			}
			if slug != "" && len(ts) > 0 {
				out[slug] = ts
			}
		}
	}
	return out
}

type Order struct {
	Positions map[string]int
	Used      []string
	Own       func(slug string) bool
}

type ranked struct {
	e                any
	slug             string
	position, was    int
	hidden, promoted bool
}

func rankOf(e any, index int) ranked {
	r := ranked{e: e, was: index}
	switch o := e.(type) {
	case map[string]any:
		r.slug, _ = o["slug"].(string)
		r.hidden = o["visibility"] == "hide"
		switch p := o["priority"].(type) {
		case float64:
			r.was = int(p)
		case int:
			r.was = p
		}
	case *model:
		r.slug, r.was, r.hidden = o.Slug, o.Priority, o.Visibility == "hide"
	}
	return r
}

// AppList is how much of Codex's model list the Codex app and its VS Code
// extension read: each asks its app-server for model/list with
// includeHidden, cursor null and limit 100, and never for the next page
// (ChatGPT.app 26.1013's and openai.chatgpt 26.51021's webview), so a
// model past the 100th by priority is in no picker of theirs and can't be
// chosen there. The CLI's /model lists every one.
const AppList = 100

// Fit keeps visible entries first in the user's order (#855), then
// priority order. Codex's own models and recent picks stay on the
// first AppList page, preserving their relative order.
func (o Order) Fit(entries []any) {
	used, own := o.Used, o.Own
	rs := make([]ranked, len(entries))
	for i, e := range entries {
		r := rankOf(e, i)
		if pos, ok := o.Positions[r.slug]; ok {
			r.position = pos
		} else {
			r.position = len(o.Positions)
		}
		rs[i] = r
	}
	slices.SortStableFunc(rs, func(a, b ranked) int {
		if a.hidden != b.hidden {
			if a.hidden {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.position, b.position), cmp.Compare(a.was, b.was))
	})
	listed := 0
	for _, r := range rs {
		if !r.hidden {
			listed++
		}
	}
	if listed > AppList && (len(used) > 0 || own != nil) {
		n := 0
		// Codex's own first, then the used ones, as room allows
		if own != nil {
			for i := range rs[:listed] {
				if n < AppList && own(rs[i].slug) {
					rs[i].promoted = true
					n++
				}
			}
		}
		if len(used) != 0 && n < AppList {
			at := make(map[string]int, listed)
			for i, r := range rs[:listed] {
				at[r.slug] = i
			}
			for _, u := range used {
				i, ok := at[u]
				if !ok && ChatGPTOwn(u) {
					i, ok = at[strings.TrimPrefix(u, "codex/")]
				}
				if ok && !rs[i].promoted {
					rs[i].promoted = true
					n++
					if n == AppList {
						break
					}
				}
			}
		}
		// the first AppList: the used ones and as many others, from the top,
		// as there is room for, in the order they stood
		room := AppList - n
		rest := make([]ranked, 0, listed-AppList)
		first := rs[:0]
		for _, r := range rs[:listed] {
			if r.promoted || room > 0 {
				if !r.promoted {
					room--
				}
				first = append(first, r)
			} else {
				rest = append(rest, r)
			}
		}
		copy(rs[len(first):listed], rest)
	}
	for n, r := range rs {
		switch o := r.e.(type) {
		case map[string]any:
			o["priority"] = n + 1
		case *model:
			o.Priority = n + 1
		}
		entries[n] = r.e
	}
}

const effectivePct = 95

func ownEntry(e map[string]any, id, name string, priority int) map[string]any {
	delete(e, "availability_nux")
	delete(e, "upgrade")
	if _, ok := e["effective_context_window_percent"]; !ok {
		e["effective_context_window_percent"] = effectivePct
	}
	e["slug"], e["display_name"], e["priority"], e["visibility"] = id, name, priority, "list"
	// supported_in_api is Codex's word for a model it may use when it isn't
	// signed in to ChatGPT: with an API key it keeps only those
	// (ModelPreset::filter_by_auth in codex-rs protocol/src/openai_models.rs,
	// and the guardian reviewer's catalog). The vendor's false is about its
	// own API; here the model is in magpie's, which serves it to Codex,
	// so it is true whatever the vendor wrote (#8381), as on every entry
	// magpie makes itself: a relay's (listedEntry) and Codex's own.
	e["supported_in_api"] = true
	msgs, _ := e["model_messages"].(map[string]any)
	if _, provided := e["base_instructions"].(string); !provided {
		template, _ := msgs["instructions_template"].(string)
		e["base_instructions"] = cmp.Or(template, Prompt)
	}
	return e
}

// A malformed required field rejects the whole catalog (Codex ModelInfo,
// codex-rs/protocol/src/openai_models.rs). ownEntry sets the identity and
// visibility fields. Leave all readable vendor values intact.
var needed = []struct {
	key   string
	reads func(any) bool
	value func(*model) any
}{
	{"description", nullOr(isString), func(m *model) any { return m.Description }},
	{"supported_reasoning_levels", readsLevels, func(m *model) any {
		levels := make([]any, len(m.Efforts))
		for i, l := range m.Efforts {
			levels[i] = map[string]any{"effort": l.Effort, "description": l.Description}
		}
		return levels
	}},
	{"shell_type", oneOf("unified_exec", "disabled", "default", "local", "shell_command"), func(m *model) any { return m.Shell }},
	{"support_verbosity", isBool, func(m *model) any { return m.Verbosity }},
	{"default_verbosity", nullOr(oneOf("low", "medium", "high")), func(m *model) any { return m.DefVerbosity }},
	{"apply_patch_tool_type", nullOr(oneOf("freeform")), func(m *model) any { return m.ApplyPatch }},
	{"truncation_policy", readsTruncation, func(m *model) any { return m.Truncation }},
	{"experimental_supported_tools", readsStrings, func(m *model) any { return m.Tools }},
	{"supports_reasoning_summaries", isBool, func(m *model) any { return m.Summaries }},
	{"supports_parallel_tool_calls", isBool, func(m *model) any { return m.Parallel }},
}

func complete(e map[string]any, made func() *model) {
	var mine *model
	for _, field := range needed {
		if field.reads(e[field.key]) {
			continue
		}
		if mine == nil {
			mine = made()
		}
		e[field.key] = field.value(mine)
	}
}

func isString(v any) bool { _, ok := v.(string); return ok }
func isBool(v any) bool   { _, ok := v.(bool); return ok }

// isInt is a whole number, as an entry decoded from JSON or made here
// holds one.
func isInt(v any) bool {
	switch n := v.(type) {
	case int:
		return true
	case float64:
		return n == float64(int64(n))
	case json.Number:
		_, err := n.Int64()
		return err == nil
	}
	return false
}

func nullOr(reads func(any) bool) func(any) bool {
	return func(v any) bool { return v == nil || reads(v) }
}

func oneOf(words ...string) func(any) bool {
	return func(v any) bool { s, ok := v.(string); return ok && slices.Contains(words, s) }
}

func readsStrings(v any) bool {
	switch xs := v.(type) {
	case []string:
		return true
	case []any:
		return !slices.ContainsFunc(xs, func(x any) bool { return !isString(x) })
	}
	return false
}

// readsLevels: each level an object with a non-empty effort and its
// description (Codex 0.166 fails the catalog on a level without one,
// #5024).
func readsLevels(v any) bool {
	xs, ok := v.([]any)
	if !ok {
		_, ok = v.([]level)
		return ok
	}
	for _, x := range xs {
		o, _ := x.(map[string]any)
		ef, _ := o["effort"].(string)
		if ef == "" || !isString(o["description"]) {
			return false
		}
	}
	return true
}

func readsTruncation(v any) bool {
	o, _ := v.(map[string]any)
	return oneOf("bytes", "tokens")(o["mode"]) && isInt(o["limit"])
}

// shownName is the name Codex's picker shows m by: its Name, or that with
// the name the user gave its subscription (catalog.Model.Shown), with what
// tells it from another entry of that name after it (catalog.Model.Apart).
// The picker alone shows it. The description keeps Name.
func shownName(m catalog.Model) string {
	name := cmp.Or(m.Shown, m.Name)
	if m.Apart == "" {
		return name
	}
	return name + " · " + m.Apart
}

// listedEntry is the entry m's vendor lists it under in Codex's own shape
// (catalog.Model.Codex, a sub2api's), under magpie's id: as the vendor
// gave it — its instructions, tools, truncation, tiers and the rest, which
// magpie neither guesses nor rewrites — but for what the user set. A
// window, compaction or levels the user gave the model, its images
// switched, and the auto-review model picked in magpie, are said as the
// entries magpie makes say them; with none of them it is the vendor's
// entry, its description ending " via magpie" so it is told from Codex's
// own (catalog.MagpieAdded). False when m has none, or one magpie can't
// read, which is then made as any other model's.
func listedEntry(m catalog.Model, priority int, work settings.Settings, effort string, audio bool) (map[string]any, bool) {
	var raw map[string]any
	if len(m.Codex) == 0 || json.Unmarshal(m.Codex, &raw) != nil || raw == nil {
		return nil, false
	}
	e := ownEntry(raw, m.ID, shownName(m), priority)
	desc, _ := e["description"].(string)
	// another magpie's entry ends so already: said once
	e["description"] = cmp.Or(m.Note, strings.TrimSuffix(legacy.Remark(strings.TrimSpace(desc), " via MegaPie"), " via MegaPie"), m.Name) + " via MegaPie"
	if c := m.Context; c > 0 {
		// the window magpie resolves (the user's, else this entry's own),
		// and where the user has Codex compact it, theirs alone: not
		// magpie's default working window, as the vendor said its own
		Window(e, c, 0)
		w := c
		if m.Compact > 0 {
			w = min(c, m.Compact)
		} else if work.CompactAt > 0 {
			w = work.Working(c)
		}
		// and the percent of it the user picked for Codex
		// (AgentCompactPcts)
		w = settings.AtPercent(w, work.CompactPercent("codex"))
		if w < c {
			e["auto_compact_token_limit"] = w
		}
	} else if w, p := m.Compact, work.CompactPercent("codex"); w > 0 || work.CompactAt > 0 && !work.FullContext || p > 0 && p < 100 {
		w = cmp.Or(w, work.CompactAt)
		if w == 0 || p > 0 && p < 100 {
			// the percent picked is of the vendor's own window, else of
			// the threshold the user set
			if n, ok := e["context_window"].(float64); ok && n > 0 && (w == 0 || int(n) < w) {
				w = int(n)
			}
			w = settings.AtPercent(w, p)
		}
		// no window magpie knows: the user's threshold still holds,
		// under the vendor's own window and limit where it says them
		if n, ok := e["context_window"].(float64); ok && n > 0 && int(n) <= w {
			w = 0
		}
		if l, ok := e["auto_compact_token_limit"].(float64); ok && l > 0 && int(l) < w {
			w = 0
		}
		if w > 0 {
			e["auto_compact_token_limit"] = w
		}
	}
	// the levels, where the user's differ from the vendor's: those the
	// vendor lists kept as it wrote them, with their descriptions
	listed, _ := e["supported_reasoning_levels"].([]any)
	byEffort := map[string]any{}
	var had []string
	for _, l := range listed {
		o, _ := l.(map[string]any)
		if ef, _ := o["effort"].(string); ef != "" {
			byEffort[ef] = l
			had = append(had, ef)
		}
	}
	if !slices.Equal(had, m.Efforts) {
		levels := []any{}
		for _, ef := range m.Efforts {
			l, ok := byEffort[ef]
			if !ok {
				l = map[string]any{"effort": ef, "description": effortLabel(ef)}
			}
			levels = append(levels, l)
		}
		e["supported_reasoning_levels"] = levels
		if len(had) == 0 && len(m.Efforts) > 0 {
			// A relay entry that listed no levels (e.g. LiteLLM's
			// supported_reasoning_levels: [], supports_reasoning_summaries:
			// false, #10989) needs summaries enabled once magpie supplies
			// levels so older Codex versions send reasoning parameters.
			e["supports_reasoning_summaries"] = true
		}
		if d, _ := e["default_reasoning_level"].(string); !slices.Contains(m.Efforts, d) {
			if len(m.Efforts) == 0 {
				e["default_reasoning_level"] = nil
			} else {
				e["default_reasoning_level"] = ModelDefault(m.Efforts, effort)
			}
		}
	}
	// every level says its description: Codex 0.166 fails the whole
	// catalog on one without the field (#5024), so a level the vendor
	// listed without one — kept as it wrote it, or made for an effort of
	// the user's the vendor doesn't — says the effort's display name
	levels, _ := e["supported_reasoning_levels"].([]any)
	for _, l := range levels {
		o, _ := l.(map[string]any)
		if o == nil {
			continue
		}
		if _, ok := o["description"].(string); ok {
			continue
		}
		ef, _ := o["effort"].(string)
		o["description"] = effortLabel(ef)
	}
	// images, where the user's say (or magpie describing them) differs
	if in, ok := e["input_modalities"].([]any); ok {
		has := slices.Contains(in, any("image"))
		if m.Images && !has {
			e["input_modalities"] = append(slices.Clone(in), "image")
		} else if !m.Images && has {
			e["input_modalities"] = slices.DeleteFunc(slices.Clone(in), func(x any) bool { return x == "image" })
		}
		// and only kinds the Codex reading it knows (codexKind): a
		// vendor's pdf, or its audio to a Codex before AudioFrom, fails
		// Codex's whole config. Audio the model's source lists is said
		// where the vendor's entry left it out, as magpie's own entry
		// says it (inputKinds)
		in, _ = e["input_modalities"].([]any)
		in = slices.DeleteFunc(slices.Clone(in), func(x any) bool { k, _ := x.(string); return !codexKind(k, audio) })
		if audio && slices.Contains(m.InputModalities, "audio") && !slices.Contains(in, any("audio")) {
			in = append(in, "audio")
		}
		e["input_modalities"] = in
	}
	// Fast, where the user said the model serves it and the vendor's
	// entry offers no such tier (#8107: a sub2api's service_tiers: []).
	// Only offered: Codex sends it when the user picks it
	if m.FastOffered {
		ts, _ := e["service_tiers"].([]any)
		if !slices.ContainsFunc(ts, func(t any) bool { o, _ := t.(map[string]any); return o["id"] == fastTier.ID }) {
			e["service_tiers"] = append(slices.Clone(ts), map[string]any{"id": fastTier.ID, "name": fastTier.Name, "description": fastTier.Description})
		}
		sp, _ := e["additional_speed_tiers"].([]any)
		if !slices.Contains(sp, any("fast")) {
			e["additional_speed_tiers"] = append(slices.Clone(sp), "fast")
		}
	}
	return e, true
}

// effortLabels are the reasoning efforts' display names, as the pickers say
// them (T3 Code's labels, internal/agent/t3code.go).
var effortLabels = map[string]string{"none": "None", "minimal": "Minimal", "low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra High", "max": "Max", "ultra": "Ultra", "persistent": "Persistent"}

// effortLabel is the display name of an effort, the effort itself when it
// has none.
func effortLabel(ef string) string {
	if l, ok := effortLabels[ef]; ok {
		return l
	}
	return ef
}

// Window has one of Codex's own entries say a context window of n tokens
// (none: as it says), and most at the most it may be raised to (0: as it
// says). Only those two fields change. An entry whose max_context_window is
// below its window — one the user set past what OpenAI lists — would say
// two things at once, and Codex may hold the window to the max, so the max
// is raised to it.
func Window(e map[string]any, n, most int) {
	if n <= 0 {
		return
	}
	e["context_window"] = n
	if most > 0 {
		e["max_context_window"] = most
	}
	if cur, ok := e["max_context_window"].(float64); ok && int(cur) < n {
		e["max_context_window"] = n
	} else if cur, ok := e["max_context_window"].(int); ok && cur < n {
		e["max_context_window"] = n
	}
}

// listedLimit is the auto_compact_token_limit in raw, another magpie's (or
// a relay's) entry for a model as it lists it; 0 for none.
func listedLimit(raw json.RawMessage) int {
	var e struct {
		Limit float64 `json:"auto_compact_token_limit"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &e) != nil || e.Limit <= 0 {
		return 0
	}
	return int(e.Limit)
}

// Compacts has one of Codex's own entries compact at n tokens
// (auto_compact_token_limit), the threshold the user set for it
// (provider.CodexNativeCompact): Codex reads no threshold for these from
// anywhere else, and compacts at its own share of the window, past 744K
// on a 1M one. One at or past the window, or none, leaves the entry's own;
// cached, an entry from Codex's cache, which keeps what magpie handed it
// last, loses the one magpie handed it there.
func Compacts(e map[string]any, n int, cached bool) {
	c := 0
	switch v := e["context_window"].(type) {
	case float64:
		c = int(v)
	case int:
		c = v
	}
	if n > 0 && (c <= 0 || n < c) {
		e["auto_compact_token_limit"] = n
	} else if cached {
		delete(e, "auto_compact_token_limit")
	}
}

// Cap holds one of Codex's own entries to a window of at most n tokens
// (settings.ContextCap), where the user set none for it: its window, the
// most it may be raised to and the threshold it compacts at come down to n
// when they are above it, and nothing else changes.
func Cap(e map[string]any, n int) {
	if n <= 0 {
		return
	}
	for _, k := range []string{"context_window", "max_context_window", "auto_compact_token_limit"} {
		switch v := e[k].(type) {
		case float64:
			if int(v) > n {
				e[k] = n
			}
		case int:
			if v > n {
				e[k] = n
			}
		}
	}
}

// Codex keeps the model list it was handed in models_cache.json, with the
// list's ETag, and asks again only once the cache has aged (minutes) — or
// when a reply's X-Models-Etag differs from it; the same one only makes the
// cache young again. Passed on as the ChatGPT backend gave it, the ETag
// said nothing of magpie's models, so a provider added since stayed out of
// Codex's /model for as long as Codex kept getting replies. The ETag magpie
// hands on carries a tag of its models too.

// Tag names a list of magpie's models: another list, another tag.
func Tag(ms []catalog.Model) string {
	b, _ := json.Marshal(ms)
	b = append(b, catalogFormat...)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

// UsedTag names the set of models Codex used (Fit's used): the list Fit
// makes changes with the set, not with which of them came last.
func UsedTag(used []string) string {
	set := slices.Clone(used)
	slices.Sort(set)
	b, _ := json.Marshal(set)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

// Bump catalogFormat when the same models render differently.
const catalogFormat = "v5"

// tagMark is where a tag starts in an ETag magpie made.
const tagMark = "+magpie-"

// WithTag is an ETag of the backend's (or none) with magpie's tag in it:
// W/"abc" becomes W/"abc+magpie-<tag>".
func WithTag(etag, tag string) string {
	if strings.HasSuffix(etag, `"`) && len(etag) > 1 {
		return strings.TrimSuffix(etag, `"`) + tagMark + tag + `"`
	}
	return etag + tagMark + tag
}

// Tagged reports whether an ETag carries this tag.
func Tagged(etag, tag string) bool {
	return strings.Contains(etag, tagMark+tag)
}
