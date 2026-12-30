package access

import "github.com/yetone/magpie/internal/provider"

// Account references are shared only within a single list. A later request
// must see edits to the accounts and the models each of them serves.
type catalogAccounts map[string][]provider.AccountRef

func (who Identity) hasServingAccount(p *provider.Provider, model string, accounts catalogAccounts) bool {
	if len(who.Accounts) == 0 {
		return true
	}
	refs, ok := accounts[p.ID]
	if !ok {
		refs = p.AccountIDs()
		if accounts != nil {
			accounts[p.ID] = refs
		}
	}
	if len(refs) == 0 {
		return who.AllowsAccount(p.ID, "")
	}
	for _, r := range refs {
		if !who.AllowsAccount(p.ID, r.ID) {
			continue
		}
		ref := r.User
		if r.Key {
			ref = r.ID
		}
		if p.AccountServes(ref, model) {
			return true
		}
	}
	return false
}

func (who Identity) VisibleModel(p *provider.Provider, model string) bool {
	return who.ListsModel(p, model) && who.hasServingAccount(p, model, nil)
}

// FilterCatalog keeps the catalog order. Spending limits affect requests
// while the client can still list the models and see why a call was refused.
func (who Identity) FilterCatalog(entries []provider.Entry) []provider.Entry {
	restricted := who.Restricted()
	if !restricted && (who.KeyID == "" || !provider.GroupsBound()) {
		return entries
	}
	find := provider.KeptGroupFinder()
	accounts := catalogAccounts{}
	out := make([]provider.Entry, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		if e.Group == "" {
			if !restricted || who.ListsModel(e.Provider, e.Model) && who.hasServingAccount(e.Provider, e.Model, accounts) {
				out = append(out, *e)
			}
			continue
		}
		g, ms, ok := find(e.ID)
		if !restricted {
			if !ok || !who.BarredFromGroup(&g) {
				out = append(out, *e)
			}
			continue
		}
		if !ok || !who.AllowsGroup(&g, ms) {
			continue
		}
		for j := range ms {
			if who.hasServingAccount(&ms[j].Provider, ms[j].Model, accounts) {
				out = append(out, *e)
				break
			}
		}
	}
	return out
}
