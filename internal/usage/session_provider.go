package usage

import (
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
)

type sessionMember struct {
	workspace, user string
}

type sessionAccount struct {
	name     string
	official bool
}

type sessionAccounts map[sessionMember]sessionAccount

func indexAccounts(ids []provider.CodexSessionIdentity) sessionAccounts {
	if len(ids) == 0 {
		return nil
	}
	accounts := make(sessionAccounts, len(ids))
	for _, id := range ids {
		if id.AccountID == "" || id.UserID == "" || id.User == "" {
			continue
		}
		member := sessionMember{id.AccountID, id.UserID}
		was, known := accounts[member]
		if known && was.name != id.User {
			// Conflicting names leave the member unassigned, even if a
			// later sign-in repeats one of them.
			accounts[member] = sessionAccount{}
			continue
		}
		accounts[member] = sessionAccount{id.User, was.official || id.OfficialLogin}
	}
	return accounts
}

func accountsFor(logs []sessions.Call) sessionAccounts {
	for i := range logs {
		c := &logs[i]
		if c.Agent == "codex" && c.AccountID != "" && c.UserID != "" {
			return indexAccounts(provider.CodexSessionIdentities(sessions.CodexDir()))
		}
	}
	return nil
}

func (accounts sessionAccounts) record(c sessions.Call) Record {
	r := logRecord(c)
	r.SessionProvider = c.Upstream
	if c.Agent == "codex" {
		id := accounts[sessionMember{c.AccountID, c.UserID}]
		r.SessionAccount, r.SessionOfficialLogin = id.name, id.official
	}
	return r
}
