package gateway

import (
	"bytes"
	"net/http"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func codexTiered(r *http.Request, body []byte) []byte {
	set := provider.CodexServiceTier()
	if set == "" || !fromCodex(r.Header) && agentOf(r) != "codex" {
		return body
	}
	if set == settings.CodexTierStandard {
		set = ""
	}
	return withServiceTier(body, set)
}

func keyTiered(r *http.Request, body []byte) []byte {
	set := access.Caller(r.Context()).ServiceTier
	if set == "" {
		return body
	}
	if set == settings.CodexTierStandard {
		set = ""
	}
	return withServiceTier(body, set)
}

// fastTier is body with a service_tier of "fast" as "priority", every
// other byte as it came. "fast" is Codex's own name for its Fast mode,
// which Codex sends as "priority" and nothing else
// (ServiceTier::from_request_value in openai/codex's config_types.rs,
// which reads "fast" and "priority" alike as Fast): a client that writes
// Codex's word (Archivemylife on X, gpt-6.1-sol on a Codex account) had
// it dropped by the ChatGPT backend's filter (codexBody) and by every
// check of the IR's Fast, which go by "priority". Any other tier, and a
// body with none, goes as it came.
func fastTier(body []byte) []byte {
	if t := topValue(body, tierField); t.Type != gjson.String || t.Str != "fast" {
		return body
	}
	return withServiceTier(body, "priority")
}

// codexTierNative are the service_tier values the ChatGPT backend takes on
// its native route: omitted (standard), "priority" (Fast), and "ultrafast".
// A client's own word for a tier that lane refuses — such as "flex", an
// OpenAI API billing tier — is stripped, matching provider.codexBody on
// /v1/responses, so the backend does not 400 every turn of the thread (#7793).
var codexTierNative = map[string]bool{"priority": true, "ultrafast": true}

// codexTierTakenOut removes a top-level service_tier that the ChatGPT
// backend refuses, leaving every other byte unchanged.
func codexTierTakenOut(body []byte) []byte {
	t := topValue(body, tierField)
	if !t.Exists() || t.Type == gjson.String && codexTierNative[t.Str] {
		return body
	}
	return withServiceTier(body, "")
}

// withServiceTier is body with its top-level service_tier set to tier, or
// without one for "", every other byte as it came. A body that isn't a
// JSON object goes as it came.
func withServiceTier(body []byte, tier string) []byte {
	cur, found, ok := topMember(body, tierField)
	if !ok || !found && tier == "" {
		return body
	}
	want := []byte(`"` + tier + `"`)
	if tier != "" && found && bytes.Equal(bytes.TrimSpace(cur), want) {
		return body
	}
	b := withoutTopMember(body, tierField)
	if tier == "" {
		return b
	}
	i := bytes.IndexByte(b, '{')
	if i < 0 {
		return body
	}
	sep := ","
	if j := skipJSONSpace(b, i+1); j < len(b) && b[j] == '}' {
		sep = ""
	}
	return insertAt(b, i+1, `"`+tierField+`":`+string(want)+sep)
}
