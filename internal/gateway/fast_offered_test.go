package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// openAITierRefusal is how OpenAI's API turns a service tier away that the
// model doesn't serve (11-18: Ultrafast on GPT-6 Sol), and how a relay in
// front of it passes that on.
const openAITierRefusal = `{"error":{"message":"Invalid service_tier argument","type":"invalid_request_error","param":null,"code":null}}`

// tierSentOf is the service tier and reasoning effort one body upstream asked
// for, on either OpenAI API.
func tierSentOf(t *testing.T, b []byte) (tier, effort string, hasTier bool) {
	t.Helper()
	var v struct {
		Tier      *string `json:"service_tier"`
		Effort    string  `json:"reasoning_effort"`
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if v.Tier != nil {
		tier, hasTier = *v.Tier, true
	}
	if effort = v.Effort; effort == "" {
		effort = v.Reasoning.Effort
	}
	return tier, effort, hasTier
}

// A preset's provider is sent no tier (TestPresetProviderGetsNoTier) until
// the user says the model serves Fast (#8107): then Fast's priority goes as
// Codex asked for it, and no other tier does.
func TestFastOfferedPresetGetsPriority(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Responses, provider.Chat} {
		t.Run(string(proto), func(t *testing.T) {
			f := &fake{t: t, reply: optionalFieldReply(proto)}
			setup(t, proto, f)
			p, err := provider.Find("fake")
			if err != nil {
				t.Fatal(err)
			}
			p.Preset = "openrouter"
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			ask := func(tier string) (string, bool) {
				t.Helper()
				if code, reply := postTo(t, New(), "/v1/responses", codexFastAsk(tier)); code != 200 {
					t.Fatalf("%d: %s", code, reply)
				}
				got, _, has := tierSentOf(t, f.got)
				return got, has
			}
			if _, has := ask("priority"); has {
				t.Fatalf("tier sent before the user said Fast: %s", f.got)
			}
			if err := providertest.SetModelFastOffered("fake/m1", true); err != nil {
				t.Fatal(err)
			}
			if got, _ := ask("priority"); got != "priority" {
				t.Errorf("tier %q sent with Fast said, want priority: %s", got, f.got)
			}
			if _, has := ask("flex"); has {
				t.Errorf("a tier the user didn't say was sent: %s", f.got)
			}
			// and taken back: the vendor's list again
			if err := providertest.SetModelFastOffered("fake/m1", false); err != nil {
				t.Fatal(err)
			}
			if _, has := ask("priority"); has {
				t.Errorf("tier sent after Fast was taken back: %s", f.got)
			}
		})
	}
}

func TestFastOfferedRefusalKeepsTierAndEffort(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Responses, provider.Chat} {
		t.Run(string(proto), func(t *testing.T) {
			f := &fake{t: t, reply: optionalFieldReply(proto)}
			var bodies [][]byte
			refusal := openAITierRefusal
			f.refuse = func(b []byte) (int, string) {
				bodies = append(bodies, append([]byte(nil), b...))
				if _, _, has := tierSentOf(t, b); has {
					return 400, refusal
				}
				return 0, ""
			}
			setup(t, proto, f)
			srv := New()

			// asked again without the tier: what isn't the user's word to
			// do (another 400 may be asked again without the cache key,
			// the tier kept)
			tierless := func() (n int) {
				for _, b := range bodies {
					if _, _, has := tierSentOf(t, b); !has {
						n++
					}
				}
				return n
			}
			// not said: as the upstream said it
			if code, _ := postTo(t, srv, "/v1/responses", codexFastAsk("priority")); code != 400 || tierless() != 0 {
				t.Fatalf("without Fast said: %d, asked %d times without the tier; want the 400, never", code, tierless())
			}

			if err := providertest.SetModelFastOffered("fake/m1", true); err != nil {
				t.Fatal(err)
			}
			for turn := range 2 {
				bodies = nil
				if code, reply := postTo(t, srv, "/v1/responses", codexFastAsk("priority")); code != 400 || !strings.Contains(reply, "Invalid service_tier argument") {
					t.Fatalf("turn %d: %d: %s", turn, code, reply)
				}
				if len(bodies) != 1 {
					t.Fatalf("turn %d: %d calls, want 1", turn, len(bodies))
				}
				if tier, effort, has := tierSentOf(t, bodies[0]); !has || tier != "priority" || effort != "high" {
					t.Errorf("turn %d: tier %q effort %q", turn, tier, effort)
				}
			}

			// another field's error, the tier in the body: not asked again
			refusal = `{"error":{"message":"Unsupported value: 'temperature' does not support 0.2 with this model.","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`
			bodies = nil
			if code, _ := postTo(t, srv, "/v1/responses", codexFastAsk("priority")); code != 400 || tierless() != 0 {
				t.Errorf("another field's error: %d, asked %d times without the tier; want the 400, never", code, tierless())
			}
		})
	}
}

// astraEntry is the reporter's (#8107, str020320): a sub2api relay lists
// GPT-6.2 Astra in Codex's shape with no reasoning but "none" and no
// service tier, so Codex offers neither levels nor Fast on it.
var astraEntry = strings.NewReplacer(
	`"gpt-6.1-terra"`, `"gpt-6.2-astra"`,
	`GPT-6.1 Terra`, `GPT-6.2 Astra`,
	`"default_reasoning_level":"medium"`, `"default_reasoning_level":"none"`,
).Replace(terraEntry[:strings.Index(terraEntry, `"supported_reasoning_levels"`)] +
	`"supported_reasoning_levels":[{"effort":"none","description":"None"}],` +
	terraEntry[strings.Index(terraEntry, `"shell_type"`):strings.Index(terraEntry, `"service_tiers"`)] +
	`"service_tiers":[]}`)

// The user's levels and Fast reach Codex's entry for a relay's own entry
// that lists neither, are kept over the relay's next list, and go back to
// the relay's when reset (#8107).
func TestCodexListedEntryUserLevelsAndFast(t *testing.T) {
	fresh(t)
	relay, base := newRelay(t)
	relay.manifest.Store(`{"models":[` + astraEntry + `]}`)
	relay.plain.Store(`{"object":"list","data":[{"id":"gpt-6.2-astra","object":"model","created":1798761600,"owned_by":"openai","display_name":"GPT-6.2 Astra"}]}`)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"gpt-6.2-astra"}, Responses: base}); err != nil {
		t.Fatal(err)
	}
	fetchRelay(t)
	const ref = "relay/gpt-6.2-astra"
	levels := func(e map[string]any) string {
		var got []string
		ls, _ := e["supported_reasoning_levels"].([]any)
		for _, l := range ls {
			o, _ := l.(map[string]any)
			s, _ := o["effort"].(string)
			got = append(got, s)
		}
		return strings.Join(got, ",")
	}
	fast := func(e map[string]any) bool {
		ts, _ := e["service_tiers"].([]any)
		for _, t := range ts {
			if o, _ := t.(map[string]any); o["id"] == "priority" {
				return true
			}
		}
		return false
	}
	speeds := func(e map[string]any) []any { s, _ := e["additional_speed_tiers"].([]any); return s }

	e := codexEntry(t, ref)
	if got := levels(e); got != "none" || fast(e) || len(speeds(e)) != 0 {
		t.Fatalf("before: levels %q, Fast %v, speeds %v; want the relay's none, no Fast: %.300v", got, fast(e), speeds(e), e)
	}

	if err := provider.SetModelPrefs("relay", map[string]provider.ModelPref{"gpt-6.2-astra": {
		Override: &[]string{"low", "medium", "high", "xhigh"}, FastOffered: new(true),
	}}); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		e := codexEntry(t, ref)
		if got := levels(e); got != "low,medium,high,xhigh" {
			t.Errorf("%s: levels %q, want the user's low,medium,high,xhigh", when, got)
		}
		if !fast(e) || !slices.Contains(speeds(e), any("fast")) {
			t.Errorf("%s: service_tiers %v, additional_speed_tiers %v; want Fast offered", when, e["service_tiers"], speeds(e))
		}
		if b, _ := e["base_instructions"].(string); !strings.HasPrefix(b, "You are Codex, based on GPT-6.2 Astra.") {
			t.Errorf("%s: the relay's entry wasn't the one kept: %.80v", when, e["base_instructions"])
		}
	}
	check("set")
	// the relay's next list says the same as before: the user's word holds
	fetchRelay(t)
	check("after the relay's list again")

	if err := provider.SetModelPrefs("relay", map[string]provider.ModelPref{"gpt-6.2-astra": {
		Override: &[]string{}, FastOffered: new(false),
	}}); err != nil {
		t.Fatal(err)
	}
	e = codexEntry(t, ref)
	if got := levels(e); got != "none" || fast(e) || len(speeds(e)) != 0 {
		t.Errorf("reset: levels %q, Fast %v, speeds %v; want the relay's again", got, fast(e), speeds(e))
	}
}
