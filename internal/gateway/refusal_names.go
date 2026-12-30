package gateway

import (
	"context"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// A refusal may identify accounts assigned to the key and those shown
// by its quotas. Compare stable IDs before formatting any display name.
func refusalNames(who access.Identity) *quotaScope {
	who = who.ForDisclosure()
	if !heldKey(who) {
		return nil
	}
	if who.Quotas {
		return newQuotaScope(who, provider.Catalog())
	}
	return &quotaScope{who: who}
}

func (s *quotaScope) names(pid, id string) bool {
	if s == nil {
		return true
	}
	if id == "" || !s.who.AllowsAccount(pid, id) {
		return false
	}
	ref := pid + "/" + id
	if slices.ContainsFunc(s.who.Accounts, func(a string) bool { return strings.EqualFold(a, ref) }) {
		return true
	}
	if !s.provider(pid) {
		return false
	}
	refs, _ := s.accounts(pid)
	for _, a := range refs {
		if strings.EqualFold(a.ID, id) {
			return s.account(pid, a)
		}
	}
	return false
}

func (s *quotaScope) modelAccount(w Weighed) string {
	if s.names(w.Provider, w.AccountID) {
		return strings.TrimSpace(w.Name + " " + w.shown())
	}
	return w.Name
}

// Checkpoints and strict conversations can outlive the account itself.
func (s *quotaScope) restName(rest string) (string, bool) {
	if s == nil {
		return provider.RestShown(rest), true
	}
	pid, user, id, _ := provider.RestParts(rest)
	if user != "" {
		ref, err := provider.ResolveAccount(pid, user)
		if err != nil {
			return provider.RestShown(pid), false
		}
		_, id, _ = strings.Cut(ref, "/")
	}
	if !s.names(pid, id) {
		return provider.RestShown(pid), false
	}
	return provider.RestShown(rest), true
}

func (c *candidate) replyLabel(ctx context.Context) string {
	if c.rest == c.p.ID || !refusalNames(access.Caller(ctx)).names(c.p.ID, c.p.AccountID()) {
		return c.p.ID
	}
	return c.label()
}
