// Package providertest sets one thing of a provider or a model for other
// packages' tests, where the app saves a whole form.
package providertest

import (
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

func pref(ref string, p provider.ModelPref) error {
	pid, model, _ := strings.Cut(ref, "/")
	return provider.SetModelPrefs(pid, map[string]provider.ModelPref{model: p})
}

func SetModelAPI(ref, api string) error { return pref(ref, provider.ModelPref{API: &api}) }

func SetModelFastOffered(ref string, on bool) error {
	return pref(ref, provider.ModelPref{FastOffered: &on})
}

func SetModelHeaders(ref string, h map[string]string) error {
	return pref(ref, provider.ModelPref{Headers: &h})
}

func SetModelKind(ref, kind string) error { return pref(ref, provider.ModelPref{Kind: &kind}) }

func SetModelNote(ref, text string) error { return pref(ref, provider.ModelPref{Note: &text}) }

func SetModelProxy(ref, v string) error { return pref(ref, provider.ModelPref{Proxy: &v}) }

func SetModelSystemPrompt(ref, text string) error {
	return pref(ref, provider.ModelPref{System: &text})
}

func SetModelUpstream(ref, slug string) error {
	return pref(ref, provider.ModelPref{Upstream: &slug})
}

func SetModelSpec(ref string, c provider.SpecChange) error {
	_, err := provider.ChangeModelSpec(ref, c)
	return err
}

func SetFastPick(agent, id string, fast bool) error {
	tier := ""
	if fast {
		tier = "priority"
	}
	return provider.SetFastTier(agent, id, tier)
}

func SetCodexCredits(user string, on bool) error {
	mode := provider.CreditsOff
	if on {
		mode = provider.CreditsOn
	}
	return provider.SetCodexCreditsMode(user, mode)
}

func SetPlainNames(on bool) error {
	mode := provider.SuffixOn
	if on {
		mode = provider.SuffixOff
	}
	return provider.SetSuffixMode(mode)
}

func SetAffinity(id, affinity string) error {
	return edit(id, func(p *provider.Provider) { p.Affinity = affinity })
}

func SetCountFree(id string, on bool) error {
	return edit(id, func(p *provider.Provider) { p.CountFree = on })
}

func SetNativeCompaction(id string, on bool) error {
	return edit(id, func(p *provider.Provider) { p.NativeCompaction = on })
}

func edit(id string, f func(*provider.Provider)) error {
	p, err := provider.Find(id)
	if err != nil {
		return err
	}
	f(p)
	return provider.Save(*p)
}
