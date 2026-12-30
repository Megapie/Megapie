package provider

import (
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/lazyre"
)

// CanFast reports whether model, as p serves it, has a fast mode magpie
// can ask for: a ChatGPT account's GPT models (Codex's Fast), Cursor's
// models with a -fast one, an OpenAI key's GPT and o-series models on its
// Responses API (priority processing), an Anthropic key's Opus models with
// fast mode, a Claude subscription's models Claude Code has fast mode on
// (ClaudeFast: the bridge starts its Claude Code with fastMode in its
// settings, k0255947 on X), and a plugin's models it says are served at
// priority. A cloud (Bedrock, Vertex) refuses the field, so none of its
// models is. A provider the user added by
// its address (AddedByAddress) is asked for priority on a GPT model it
// serves on an OpenAI API, when the user switches it fast themselves
// (#1615): it is sent service_tier "priority" there, as Codex's own Fast
// already is (#1234), and one that turns the field away is asked again
// without it and not sent it again (the gateway's optional fields).
//
// A model the user said serves Fast (FastOffered, #8107) has it too,
// whatever its vendor's list says.
//
// model is the id p lists it by, which may be one the user gave it
// (SetModelID); what the vendor offers is read by the vendor's own id
// (OwnModelID), so a model listed as "luna" is gpt-6-luna to Codex, and a
// routing group's member of that id can be set Fast.
func CanFast(p Provider, model string) bool {
	return FastOffered(p, model) || listedFast(p, model)
}

// FastCheck is CanFast with what it reads of a provider alone read once,
// for a list of its models: a provider the user added by its address had
// IsBedrock (a walk of every API's base for its host) asked four times
// for each model, and the user's Fast settings copied twice.
type FastCheck struct {
	// each is CanFast itself: a plugin, another magpie, a subscription
	each bool
	// offered are the user's models that serve Fast (FastOffered), nil
	// where the provider can't be said to
	offered map[string]bool
	// none: a cloud (Bedrock) offers no fast mode
	none bool
	// on OpenAI's own Responses API, on Anthropic's own API, added by its
	// address on an OpenAI API other than OpenAI's
	openAI, anthropic, byAddress bool
}

// FastCheckOf is a FastCheck of p, for its models' CanFast (Can).
func FastCheckOf(p Provider) FastCheck {
	if p.IsPlugin() || p.IsRemoteMagpie() || p.Account != nil {
		return FastCheck{each: true}
	}
	var c FastCheck
	if FastOfferable(p) {
		c.offered = heldSettings().ModelFastOffered
	}
	if p.IsBedrock() {
		c.none = true
		return c
	}
	c.openAI = HostOf(p.Responses) == "api.openai.com"
	c.anthropic = HostOf(p.Anthropic) == "api.anthropic.com"
	c.byAddress = p.AddedByAddress() && !c.openAI && (p.Responses != "" || p.Chat != "")
	return c
}

// Can is CanFast(p, model), p the provider c was made of.
func (c FastCheck) Can(p Provider, model string) bool {
	if c.each {
		return CanFast(p, model)
	}
	if model != "" && c.offered[p.ID+"/"+model] {
		return true
	}
	if c.none || !c.openAI && !c.anthropic && !c.byAddress {
		return false
	}
	own := p.OwnModelID(model)
	if c.openAI && openAIFast.MatchString(own) || c.anthropic && ClaudeFast(own) {
		return true
	}
	return c.byAddress && openAIFast.MatchString(modelSlug(own))
}

// FastExtra reports whether p's fast mode on model is a Claude account's:
// Claude Code's own, which Anthropic bills to the account's usage credits
// as extra usage, never its plan, and which is held while magpie spends
// none (ClaudeExtraHeld). The GUI says so wherever the model is switched
// fast (k0255947 on X).
func FastExtra(p Provider, model string) bool {
	return p.Account != nil && p.Account.Agent == "claude" && ClaudeFast(p.OwnModelID(model))
}

// listedFast is CanFast by what magpie knows of the vendor alone, asked by
// the id p lists the model by.
func listedFast(p Provider, model string) bool {
	// the vendor's id: what its rules and lists below name the model by
	// (pluginModel and RemoteTiers read either)
	own := p.OwnModelID(model)
	if p.IsPlugin() {
		pp, ok := PluginOf(p.ID)
		if !ok {
			return false
		}
		// a model the plugin says its vendor serves at the priority tier
		// (serviceTiers, #2514), on its Chat or Responses API, which the
		// gateway sends service_tier "priority" there (Lovest on Discord:
		// only Cursor's plugin could be picked fast)
		m, listed := pluginModel(pp, model)
		if listed && pluginTierOn(pp.ID, m, "priority") {
			return true
		}
		// Cursor's plugin runs a model as its fast variant when the chat
		// request says service_tier "priority". From 0.2.2 it lists a model
		// once per context size (claude-opus-5-5@300k) and says fast on
		// the ones Cursor has a fast variant of (#1360); 0.1.x listed the
		// fast one as a model of its own, -fast, as the built-in does
		if p.PluginProvider() != "cursor" {
			return false
		}
		if listed && m.Fast {
			return true
		}
		if strings.HasSuffix(own, "-fast") {
			return false
		}
		_, ok = pluginModel(pp, own+"-fast")
		return ok
	}
	if p.IsRemoteMagpie() {
		// another magpie's model it offers its own Codex Fast on (its
		// list's service_tiers, #1234): a pick sent fast here goes on to
		// it with service_tier "priority", which it sends its vendor as
		// its own Codex's turn would be (littlekk88 on Discord: the
		// picker had no Fast for a remote magpie's model)
		return slices.Contains(RemoteTiers(p, model), "priority")
	}
	if p.Account != nil {
		switch p.Account.Agent {
		case "claude":
			// Claude Code's own fast mode (its /fast, fastMode in its
			// settings), which Anthropic bills to the account's usage
			// credits, never its plan (code.claude.com/docs/en/fast-mode)
			return ClaudeFast(own)
		case "codex":
			return strings.HasPrefix(own, "gpt-")
		case ChatGPTAPIID:
			// OpenAI's API, where its list for the sign-in says so: the
			// same "priority" Codex's /fast asks for (#7493)
			return slices.Contains(siwcTiers(own), "priority")
		case "cursor":
			if strings.HasSuffix(own, "-fast") {
				return false
			}
			_, ok := CursorVariants(own + "-fast")
			return ok
		}
		return false
	}
	if p.IsBedrock() {
		return false
	}
	// on OpenAI's Responses API: a request translated for its Chat API is
	// told no tier (TestCursorPluginFast)
	if HostOf(p.Responses) == "api.openai.com" && openAIFast.MatchString(own) {
		return true
	}
	if HostOf(p.Anthropic) == "api.anthropic.com" && ClaudeFast(own) {
		return true
	}
	return OwnFast(p, model)
}

// RemoteTiers are the service tiers another magpie's list says it offers
// on model (#1234), nil for a provider that isn't one.
func RemoteTiers(p Provider, model string) []string {
	if !p.IsRemoteMagpie() {
		return nil
	}
	for _, m := range p.liveByID(model) {
		if len(m.Tiers) > 0 {
			return m.Tiers
		}
	}
	return nil
}

// OwnFast reports whether model has a fast mode only as the user's own
// provider may serve it (#1615): a GPT model on a provider they added by
// its address, on an OpenAI API, which magpie can't tell serves priority
// and asks for it all the same when the user switches it fast. Not where
// CanFast knows the vendor's (OpenAI's own API). A model the user said
// serves Fast (FastOffered) is asked for it so too, on a preset's
// provider as well, and on OpenAI's own API. model is the id p lists it
// by, as FastOffered keeps it; whether it is a GPT model is read by the
// provider's own id of it (OwnModelID).
func OwnFast(p Provider, model string) bool {
	if FastOffered(p, model) {
		return true
	}
	if !p.AddedByAddress() || p.IsBedrock() || HostOf(p.Responses) == "api.openai.com" {
		return false
	}
	return (p.Responses != "" || p.Chat != "") && openAIFast.MatchString(modelSlug(p.OwnModelID(model)))
}

// AddedByAddress reports whether the user added the provider by its
// address: no preset, no account, no plugin. The tier an agent asks for
// goes to it as it was asked (the gateway's OwnTier).
func (p *Provider) AddedByAddress() bool {
	return p.ID != "" && p.Preset == "" && p.Account == nil && !p.IsPlugin()
}

// modelSlug is a model's id as its own vendor names it, as a provider the
// user added may serve it: openai/GPT-6-sol is gpt-6-sol.
func modelSlug(model string) string {
	model = strings.ToLower(model)
	if i := strings.LastIndex(model, "/"); i >= 0 {
		model = model[i+1:]
	}
	return model
}

var (
	openAIFast = lazyre.New(`^(gpt-|o\d)`)
	// a dated id is its model's: claude-opus-4-8-20260501
	claudeDated = lazyre.New(`-\d{8}$`)
)

// claudeFastModels are the Claude models with fast mode (speed "fast",
// beta fast-mode-2026-02-01). Fable 5.2 has it from its launch
// (2026-11-09, $16/$80 per Mtok; Claude Code 2.1.321 offers it on Fable
// 5.2 and Mythos 5.2); Fable 5.1 and before never had it. Opus 4.8's
// was taken away on 2026-11-30: Anthropic's API turns a fast request
// for it away since (code.claude.com/docs/en/fast-mode), so it is sent
// at the usual speed. Opus 5.6 has none yet: Claude Code runs it at the
// usual speed when fast is asked.
var claudeFastModels = []string{"claude-opus-5", "claude-opus-5-5", "claude-fable-5-2"}

// openAIUltraModels are the models OpenAI's API serves at service_tier
// "ultrafast" (OoopsHh on X): GPT-6.2 Astra, GPT-6.2 Sol, GPT-6 Astra and
// GPT-6.1 Sol, as its Ultrafast mode guide names them
// (developers.openai.com/api/docs/guides/ultrafast-mode), on its Responses
// API alone: on 11-18 api.openai.com's /v1/responses took the tier for these
// four and turned it away ("Invalid service_tier argument") for GPT-6 Sol
// and GPT-6.1 Terra, and /v1/chat/completions turned it away for all.
var openAIUltraModels = []string{"gpt-6.2-astra", "gpt-6.2-sol", "gpt-6-astra", "gpt-6.1-sol"}

// OpenAIUltra reports whether OpenAI's API serves model, or a dated
// snapshot of it, at service_tier "ultrafast".
func OpenAIUltra(model string) bool {
	return slices.Contains(openAIUltraModels, catalog.TrimDated(modelSlug(model)))
}

// ClaudeFast reports whether a Claude model has fast mode.
func ClaudeFast(model string) bool {
	return slices.Contains(claudeFastModels, claudeDated.ReplaceAllString(strings.ToLower(model), ""))
}
