package gui

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

type groupsJSON struct {
	Groups []groupJSON `json:"groups"`
	Pools  []poolJSON  `json:"pools"`
}
type groupJSON struct {
	provider.Group
	Ref    string     `json:"ref"`
	Ready  bool       `json:"ready"`
	Info   []lineJSON `json:"memberInfo"`
	Images bool       `json:"images"`
	Inputs []string   `json:"inputs,omitempty"`
	Offers []string   `json:"offers,omitempty"`
	Plan   []seatJSON `json:"plan,omitempty"`
}

// seatJSON is an account or key of a group, in the order the gateway would
// try them for a new conversation now (gateway.PlanGroup).
type seatJSON struct {
	Member string     `json:"member"`
	N      int        `json:"n"` // its place among its provider's own
	User   string     `json:"user,omitempty"`
	Key    string     `json:"key,omitempty"` // a key's name, or its masked self
	Resets *time.Time `json:"resets,omitempty"`
	State  string     `json:"state,omitempty"` // "resting", "spent", or "" when ready
}
type lineJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
	Off  bool   `json:"off,omitempty"` // its provider is switched off
}
type modelRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	PName    string `json:"providerName"`
	Icon     string `json:"icon,omitempty"`
	// Icons: a routing group's providers' icons, stacked in the model
	// picker as the Agents page stacks them
	Icons   []string `json:"icons,omitempty"`
	Context int      `json:"context,omitempty"` // the tokens it takes, when known
	// Efforts: the model's reasoning levels, when known — those a group's
	// member of it may be fixed at
	Efforts []string `json:"efforts,omitempty"`
	// CanFast: a group's member of it may be sent in its vendor's fast
	// mode (provider.CanFast); FastExtra: a Claude account's, billed by
	// Anthropic as extra usage (provider.FastExtra)
	CanFast   bool `json:"canFast,omitempty"`
	FastExtra bool `json:"fastExtra,omitempty"`
	// UltraOK: an account serves it Ultrafast (provider.UltraOn), so a
	// member of it may be sent so
	UltraOK bool `json:"ultraOK,omitempty"`
	// OwnFast: asked of a provider the user added by its address, which may
	// or may not serve it (provider.OwnFast, #1615)
	OwnFast bool `json:"ownFast,omitempty"`
	// ModelTest is why it can't be sent a test request of its own, as its
	// provider says it (provider.ModelTest), so a member added to a group
	// not saved yet is tested as one of a saved group is. "" when it can
	ModelTest string `json:"modelTest,omitempty"`
	// Images: agents are told it takes images (provider.Entry.Images); a
	// group's editor says of each member what it says of it (#756).
	// ImagesUnknown: nothing was read of it either way (imagesUnknown),
	// sent only when true
	Images        bool `json:"images,omitempty"`
	ImagesUnknown bool `json:"imagesUnknown,omitempty"`
	// Inputs: video and audio, when its source lists them (mediaInputs)
	Inputs []string `json:"inputs,omitempty"`
	// Sub: a subscription account serves it (Provider.Account), which the
	// Routing page says (#1839)
	Sub bool `json:"sub,omitempty"`
	// VendorPicks: an image model whose vendor picks the model itself,
	// whichever is named (a ChatGPT account's, #1865), which Settings ›
	// Images says
	VendorPicks bool `json:"vendorPicks,omitempty"`
	// Free: it costs its subscription nothing (the vendor's word); Zero: its
	// provider lists it at $0 (provider.PricedFree). The add-a-model picker
	// says free by either (jiangguochao666 on X)
	Free bool `json:"free,omitempty"`
	Zero bool `json:"zero,omitempty"`
	// Released is the day it came out (provider.Entry.ReleaseDate): the
	// Routing page's pickers offer each provider's newest first (elis_pina
	// on X); "" when nothing dates it
	Released string `json:"released,omitempty"`
	// Makes: "image" or "video" for a model that makes those and no chat
	// (provider.MakesOnly), which a group's chats never reach
	Makes string `json:"makes,omitempty"`
	// Serves: the API that is no chat the model is made for, one of Media
	// or one listed to chat with that the user marked so
	// (provider.ServesOnly), as memberJSON.Serves says it of a member
	Serves string `json:"serves,omitempty"`
}
type poolJSON struct {
	Provider string   `json:"provider"`
	Name     string   `json:"name"`
	Icon     string   `json:"icon,omitempty"`
	Kind     string   `json:"kind"` // "account" or "key"
	Who      []string `json:"who"`
	Own      []bool   `json:"own,omitempty"` // which of Who the user named: no account to hide
	Routing  string   `json:"routing"`

	// Protocol: the one its keys are made for, when the provider's keys are
	// made for more than one — each protocol's keys are a pool of their own
	Protocol provider.Protocol `json:"protocol,omitempty"`
}

func onOf(p provider.Provider) (kind string, who []string) {
	if p.Account != nil {
		who = append(who, p.AccountShown(p.Account.User))
		for _, q := range p.AlsoOn() {
			who = append(who, p.AccountShown(q.Account.User))
		}
		return "account", who
	}
	for _, k := range p.KeysOn() {
		who = append(who, provider.KeyShown(k.Name, k.Key))
	}
	return "key", who
}

// ownOn is which of onOf's accounts go by a name the user gave: that is
// theirs to read, where an account's own name is one "Hide accounts" hides
// (noteAccounts in app.js, #2462).
func ownOn(p provider.Provider) []bool {
	own := []bool{p.AccountName(p.Account.User) != ""}
	for _, q := range p.AlsoOn() {
		own = append(own, p.AccountName(q.Account.User) != "")
	}
	return own
}

// keyPools is a provider's keys by the protocol they're made for, as the
// gateway routes over them: keys made for different protocols are not one
// pool (gateway.perKeyOf).
func keyPools(p provider.Provider) []poolJSON {
	var out []poolJSON
	at := map[provider.Protocol]int{}
	for _, k := range p.KeysOn() {
		if on := p.WithKey(k); len(on.Speaks()) == 0 {
			continue // made for a protocol this provider has no endpoint for
		}
		i, ok := at[k.Protocol]
		if !ok {
			i = len(out)
			at[k.Protocol] = i
			out = append(out, poolJSON{Protocol: k.Protocol})
		}
		out[i].Who = append(out[i].Who, provider.KeyShown(k.Name, k.Key))
	}
	return out
}

func planOf(g provider.Group, ps map[string]provider.Provider) []seatJSON {
	var out []seatJSON
	for _, w := range gateway.PlanGroup(g).Rows {
		p := ps[w.Provider]
		s := seatJSON{Member: w.Member, N: 1}
		var all []string
		if w.Kind == "account" {
			s.User = w.Who
			if p.Account != nil {
				all = append(all, p.Account.User)
			}
			for _, q := range p.AlsoOn() {
				all = append(all, q.Account.User)
			}
		} else {
			s.Key = w.Who
			_, all = onOf(p)
		}
		if i := slices.Index(all, w.Who); i >= 0 {
			s.N = i + 1
		}
		// the window Smart ranks it by: one it can't use up is passed over
		if w.Unreached < len(w.Soon) && !w.Soon[w.Unreached].IsZero() {
			s.Resets = &w.Soon[w.Unreached]
		}
		switch {
		case w.Rest != nil:
			s.State = "resting"
		case w.Known && !w.CreditsFirst && w.Used >= provider.SpentShareOf(w.Routing):
			s.State = "spent"
		}
		out = append(out, s)
	}
	return out
}

func groupsState() groupsJSON {
	defer provider.Hold()()
	out := groupsJSON{Groups: []groupJSON{}, Pools: []poolJSON{}}
	ps := map[string]provider.Provider{}
	for _, p := range provider.All() {
		ps[p.ID] = p
	}
	groups := provider.Groups()
	summaries := provider.GroupSummaries(groups)
	for _, g := range groups {
		gj := groupJSON{Group: g, Ref: g.Ref()}
		if e, ok := summaries[g.ID]; ok {
			gj.Ready = true
			gj.Context, gj.Output = e.Context, e.PublishedOutput()
			gj.Images, gj.Inputs, gj.Offers = e.Images, e.Inputs, e.Efforts
			gj.Plan = planOf(g, ps)
		}
		for _, id := range g.Members {
			pid, _, _ := strings.Cut(id, "/")
			p := ps[pid]
			gj.Info = append(gj.Info, lineJSON{ID: id, Name: cmp.Or(p.Shown(), pid), Icon: p.Icon, Off: !p.On()})
		}
		out.Groups = append(out.Groups, gj)
	}
	for _, p := range provider.All() {
		if !p.On() {
			continue
		}
		if kind, who := onOf(p); kind == "account" && len(who) > 1 {
			out.Pools = append(out.Pools, poolJSON{Provider: p.ID, Name: p.Shown(), Icon: p.Icon, Kind: kind, Who: who, Own: ownOn(p), Routing: p.Routing})
			continue
		}
		pools := keyPools(p)
		for _, kp := range pools {
			// Keys made for different protocols are separate pools, so a
			// provider with two enabled keys can have one key in each pool
			if len(kp.Who) > 1 || len(pools) > 1 {
				kp.Provider, kp.Name, kp.Icon, kp.Kind, kp.Routing = p.ID, p.Shown(), p.Icon, "key", p.Routing
				if len(pools) == 1 {
					kp.Protocol = ""
				}
				out.Pools = append(out.Pools, kp)
			}
		}
	}
	return out
}
func groupRoutes(host *http.ServeMux) {
	mux := http.NewServeMux()
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !pageShown("groups") {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	host.Handle("/api/groups", serve)
	host.Handle("/api/groups/", serve)

	mux.HandleFunc("GET /api/groups", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, groupsState()) })
	mux.HandleFunc("POST /api/groups/save", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID      string
			Members []string
			Routing *string
			On      *bool
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, err)
			return
		}
		if err := provider.ConfigureGroup(in.ID, in.Members, in.Routing, in.On); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, groupsState())
	})
}
func deciderRefs(testWhy func(p provider.Provider, model string) string) []modelRef {
	out := []modelRef{}
	for _, e := range provider.PickerDeciders() {
		r := modelRef{ID: e.ID, Name: e.Name, Provider: e.Provider.ID, PName: e.Provider.Shown(), Icon: e.Provider.Icon, Sub: e.Provider.Account != nil, Released: e.ReleaseDate()}
		if testWhy != nil {
			r.ModelTest = testWhy(*e.Provider, e.Model)
		}
		out = append(out, r)
	}
	return out
}
