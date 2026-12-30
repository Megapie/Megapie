package agent

import (
	"bytes"
	"strings"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/legacy"
)

// codexID is MegaPie's provider in Codex, T3 Code's Codex among them. It
// stays magpie: a thread keeps the provider it was started on, and one a
// Codex has open changes provider only in place, for an id as long as
// "openai" (sessions.RelabelCodexThreads).
const codexID = "magpie"

// appName is what an agent's own lists call MegaPie.
const appName = "MegaPie"

// derived are the names made of magpieID, for useID to make again.
// TestEveryNameFollowsTheID finds one left out.
func derived() []*string {
	out := []*string{
		&agyOverride, &anteProvider, &atomcodeAccount, &atomcodeModels,
		&bubEntry, &codexProfileFile, &copilotAppRow, &copilotAppModel, &copilotJBConfig, &copilotJBKey, &copilotJBModels,
		&deeptutorProfile, &deeptutorModel, &droidID, &dshMark, &dshRoute, &dshAltRoute, &gooseProviderID,
		&grokModelTable, &grokAppChannel, &hermesAnthropicID, &jcodeProfile, &jcodeModels, &jugglerAccount, &jugglerKey,
		&kimiModelTable, &mcodeProvider, &mcodeEntry, &newMaxID, &obsCopilotMagpie, &ocrEntry, &oiEntry,
		&ompEvery, &openClawProvider, &openClawAll, &openCodeV1Key, &openCodeNativeKey, &ombInstance,
		&piDesktopID, &piDesktopSecretRef, &piRoamEntry, &snowProfile, &zedProvider,
	}
	for _, l := range [][]string{atomcodeTablePrefixes, atomcodeAccountNames} {
		for i := range l {
			out = append(out, &l[i])
		}
	}
	for i := range dshKinds {
		out = append(out, &dshKinds[i].key)
	}
	for i := range liveAgentKinds {
		out = append(out, &liveAgentKinds[i].key)
	}
	return out
}

// useID has every agent known by id until the func it answers is called.
func useID(id string) (back func()) {
	was := magpieID
	set := func(from, to string) {
		for _, p := range derived() {
			*p = strings.Replace(*p, from, to, 1)
		}
		magpieID = to
		hermesMode = map[string]string{magpieID: "chat_completions", hermesAnthropicID: "anthropic_messages"}
		vscodeGroup = vscodeGroupOf(vscodeEndpoint)
		airAgent = appName
		if to == legacy.Agents {
			airAgent = "Magpie"
		}
	}
	set(was, id)
	return func() { set(id, was) }
}

// writtenByUs says b is a file MegaPie wrote whole for an agent, which
// opens with mark, or with the mark it had before.
func writtenByUs(b []byte, mark string) bool {
	b = edit.TrimBOM(b)
	return bytes.HasPrefix(b, []byte(mark)) || bytes.HasPrefix(b, []byte(legacy.FileMark))
}
