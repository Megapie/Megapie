package gateway

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/provider"
)

// codexSignInToken is Codex's ChatGPT sign-in as Codex keeps it, which
// tests set.
var codexSignInToken = provider.CodexSignInAsKept

// codexOwnOffMagpie is the request a Codex on this computer sent to /v1
// for one of its own models that magpie serves nothing for, put on the
// ChatGPT backend's route (CodexPath) and signed with Codex's own ChatGPT
// sign-in, as Codex's built-in provider would have sent it. A thread
// keeps the provider it was started on: one started while magpie was
// Codex's provider (its API, or the takeover of a used-up account) goes
// on sending to /v1 after Codex is disconnected or set back to ChatGPT,
// and an official model picked in it (gpt-6.1-sol) met "magpie knows no
// model" whenever no ChatGPT account in magpie serves it (iuengei on
// Discord). nil when that isn't the case: a model magpie serves, switched
// off or a group; a model not OpenAI's; a request from another
// computer or held by its gateway key. Codex's sign-in not to be had
// (subscription accounts off in magpie, signed out, expired), why is what
// the request is answered instead of the bare 404: what sends it here and
// what to do.
func codexOwnOffMagpie(r *http.Request, body []byte, model string) (to *http.Request, why string) {
	if model == "" || strings.Contains(model, "/") || !local(r) {
		return nil, ""
	}
	if !fromCodex(r.Header) && agentOf(r) != "codex" {
		return nil, ""
	}
	if _, _, ok := provider.Resolve(model); ok {
		return nil, ""
	}
	if provider.IsGroupRef(model) {
		return nil, ""
	}
	if _, ok := provider.GroupFor(model); ok {
		return nil, ""
	}
	if _, off := provider.SwitchedOff(model); off {
		return nil, ""
	}
	if _, keyHeld := keyHolds(r); keyHeld {
		return nil, ""
	}
	if accountHoldsOn(r, "codex") {
		return nil, ""
	}
	if listed, version := codexcat.CachedModel(model); !listed && !codexDeskLists(model) {
		if !openAIListed(model) {
			return nil, ""
		}
		if codexSignInLacks(model, version) {
			return nil, fmt.Sprintf("%q is not one of the models ChatGPT lists for the account Codex is signed in to, and no ChatGPT account in MegaPie serves it. "+
				"This Codex thread was started while MegaPie was Codex's model provider, so it is still sent to MegaPie, which puts Codex's own models on Codex's own sign-in. "+
				"Pick a model that account's plan has, or add a ChatGPT account whose plan has %q in MegaPie (Providers)", model, model)
		}
	}
	tok, acct, err := codexSignInToken()
	if err != nil || tok == "" {
		if err == nil {
			err = errors.New("Codex is signed out")
		}
		return nil, fmt.Sprintf("%q is one of Codex's own models, and this Codex thread was started while MegaPie was Codex's model provider, so it is still sent to MegaPie whatever Codex is set to now. "+
			"No ChatGPT account in MegaPie serves it, and MegaPie can't send it on Codex's own ChatGPT sign-in: %v. "+
			"Start a new thread in Codex for its own models, or add Codex's ChatGPT account in MegaPie (Providers)", model, err)
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = CodexPath + "/responses"
	r2.URL.RawPath = ""
	r2.RequestURI = ""
	r2.Body = io.NopCloser(bytes.NewReader(body))
	r2.ContentLength = int64(len(body))
	r2.Header.Del("Content-Encoding")
	r2.Header.Del("Content-Length")
	// magpie's key and the header that names magpie Codex's provider are
	// magpie's own, never sent on to OpenAI
	r2.Header.Del("X-Api-Key")
	r2.Header.Del("X-Openai-Actor-Authorization")
	r2.Header.Set("Authorization", "Bearer "+tok)
	if acct != "" {
		r2.Header.Set("Chatgpt-Account-Id", acct)
	}
	return r2, ""
}

// openAIListed: the catalog has model among OpenAI's.
func openAIListed(model string) bool {
	for _, m := range catalog.Provider("openai") {
		if m.ID == model {
			return true
		}
	}
	return false
}

// A model missing from an older client's list may still be available.
// The backend can restrict a model by client version as well as by plan.
func codexSignInLacks(model, cacheVersion string) bool {
	now := codexDeskVersion()
	if cacheVersion != "" && !codexDeskBehind(cacheVersion, now) {
		return true
	}
	who := codexDeskWho()
	codexDesk.Lock()
	defer codexDesk.Unlock()
	return len(codexDesk.slugs) > 0 && codexDesk.who == who && !codexDeskBehind(codexDesk.ver, now) && !codexDesk.slugs[model]
}
