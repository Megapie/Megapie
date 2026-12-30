package gateway

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// commandCodeSession returns the CommandCode-Session-Id header value for an
// API-key request to Command Code's Provider API (#10934): the caller's own
// CommandCode-Session-Id, else any agent session header (sessionOf, then
// OpenCode 2's x-opencode-session-id), else the request body's
// prompt_cache_key, else the deterministic conversation id derived from the
// opening turn. Normalized to printable ASCII 1..256 chars. Empty for other
// providers and subscription plugins. User-configured provider headers run
// after this in Sign and win.
func commandCodeSession(p provider.Provider, in http.Header, body []byte, namedSession, convSession string) string {
	if !p.IsCommandCodeAPI() {
		return ""
	}
	if v := provider.CommandCodeSessionValue(in.Get(provider.CommandCodeSessionHeader)); v != "" {
		return v
	}
	seed := namedSession
	if seed == "" {
		seed = sessionOf(in)
	}
	if seed == "" {
		seed = strings.TrimSpace(in.Get("x-opencode-session-id"))
	}
	if seed == "" {
		seed = strings.TrimSpace(topGet(body, "prompt_cache_key").String())
	}
	if seed == "" {
		seed = cmp.Or(convSession, conversationID(in, body))
	}
	return provider.CommandCodeSessionValue(seed)
}

// bodyArrivalTimeout is Command Code's upload timeout, whose request can
// be sent again after a pause (#9146).
func bodyArrivalTimeout(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &e) == nil && e.Error.Code == "invalid_request" &&
		e.Error.Message == "The request body did not arrive in time."
}

// sessionIDRequired is Command Code's 400 when a request reaches its
// Provider API without a session id header (#10934): another provider in
// the group may answer, while retrying the same one cannot fix it and
// neither the key nor the account is at fault.
func sessionIDRequired(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	code := strings.TrimSpace(topGet(body, "error.code").String())
	if strings.EqualFold(code, "session_id_required") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(topGet(body, "error.type").String()), "session_id_required")
}
