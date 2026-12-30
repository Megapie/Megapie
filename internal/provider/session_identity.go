package provider

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
)

// A CodexSessionIdentity identifies a workspace member. A login does
// not establish which provider handled a direct call.
type CodexSessionIdentity struct {
	AccountID, UserID, User string
	OfficialLogin           bool
}

func currentCodexIdentity(dir string) (CodexSessionIdentity, bool) {
	b, ok := CodexSignIn(dir)
	if !ok {
		return CodexSessionIdentity{}, false
	}
	return codexSessionIdentity(b)
}

// CodexSignedInAccount is the account id Codex sends as chatgpt-account-id.
func CodexSignedInAccount() string {
	id, _ := currentCodexIdentity(appdir.CodexHome())
	return id.AccountID
}

func CodexSessionIdentities(dir string) []CodexSessionIdentity {
	var saved []CodexSessionIdentity
	seen := make(map[CodexSessionIdentity]bool)
	for _, l := range sharedLogins() {
		if l.Agent != "codex" {
			continue
		}
		if id, ok := codexSessionIdentity(l.Auth); ok {
			id.User = cmp.Or(l.User, id.User)
			if !seen[id] {
				seen[id] = true
				saved = append(saved, id)
			}
		}
	}
	if current, ok := currentCodexIdentity(dir); ok {
		current.User = savedCodexName(saved, current)
		if !seen[current] {
			saved = append(saved, current)
		}
	}
	return saved
}

// Workspace seats can share an email. Use the name saved for this seat
// without moving it to the front of the usage cache key (#1424).
func savedCodexName(saved []CodexSessionIdentity, id CodexSessionIdentity) string {
	for _, s := range saved {
		if s.AccountID == id.AccountID && s.UserID == id.UserID &&
			(strings.EqualFold(s.User, id.User) || strings.HasPrefix(strings.ToLower(s.User), strings.ToLower(id.User)+" · ")) {
			return s.User
		}
	}
	return id.User
}

func codexSessionIdentity(b []byte) (CodexSessionIdentity, bool) {
	var a codexAuth
	if json.Unmarshal(b, &a) != nil || a.AuthMode == "apikey" {
		return CodexSessionIdentity{}, false
	}
	claims := jwtClaims(a.Tokens.IDToken)
	id := cmp.Or(a.Tokens.AccountID, claimString(claims, "https://api.openai.com/auth", "chatgpt_account_id"))
	user := codexUser(claims)
	return CodexSessionIdentity{AccountID: id, OfficialLogin: a.AuthMode == "chatgpt",
		UserID: cmp.Or(claimString(claims, "https://api.openai.com/auth", "chatgpt_user_id"), claimString(claims, "https://api.openai.com/auth", "user_id")), User: user}, id != "" && user != ""
}
