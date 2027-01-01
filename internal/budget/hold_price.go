package budget

import (
	"strings"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// unknownInputPrice and unknownOutputPrice are what a request is held at,
// in USD per million tokens of its input and of its reply, when neither its
// model's price nor the price of any model the providers serve is known:
// the highest standard prices of the frontier models models.dev lists
// (gpt-5.4-pro's and gpt-5.5-pro's $30 and $180, 2026-12). Such a request is
// held, not refused: a hold only keeps the requests beside it within the
// cap.
const (
	unknownInputPrice  = 30.0
	unknownOutputPrice = 180.0
)

// Expected is what a request is expected to come to: what the latest calls
// like it did (usage.MeanCall), for a prompt of its size. While there are
// none it is the most it may come to, never nothing: a reply as long as it
// asks for, or as its model writes.
type Expected struct {
	Tokens int64          // its body's, at 4 bytes a token, and its reply's
	USD    float64        // what they cost
	Mean   usage.CallMean // what a call like it came to, zero while there are none
}

// Expect is what a request for model with the gateway key keyID is expected
// to come to. body is its size in bytes, -1 when unknown, and reply the
// most tokens it asks its reply to hold, 0 when it doesn't say.
func Expect(keyID, model string, body, reply int64, now time.Time) Expected {
	asked, may := usage.CallsLike{Model: named(model)}, answering(model)
	like := append(may, asked)
	if len(may) > 1 {
		// which of them answers is routing's choice, that the calls which
		// asked the same tell
		like = append([]usage.CallsLike{asked}, may...)
	}
	return expect(keyID, like, model, body, reply, now)
}

// ExpectOf is Expect of a request that model of the provider pid is to
// answer, whatever it asked for.
func ExpectOf(keyID, pid, model string, body, reply int64, now time.Time) Expected {
	return expect(keyID, []usage.CallsLike{{Provider: pid, Model: model}}, pid+"/"+model, body, reply, now)
}

func expect(keyID string, like []usage.CallsLike, model string, body, reply int64, now time.Time) Expected {
	prompt := max(body, 0) / 4
	mean, known := usage.MeanCall(keyID, like, now)
	switch {
	case known:
		reply = int64(mean.Output)
	case named(model) != "": // a request that names no model asks none for a reply
		reply = mostReply(like, reply)
	}
	e := Expected{Tokens: prompt + reply, Mean: mean}
	// a body is all of the prompt, what is read from the cache included, and
	// so are the tokens the calls' cost is of (#7803)
	switch all := mean.Tokens(true); {
	case mean.USD > 0 && all > 0:
		e.USD = float64(e.Tokens) * mean.USD / all
	case mean.USD > 0: // priced by the call, as an image is
		e.USD = mean.USD
	default:
		at := holdPrice(model, prompt, now)
		e.USD = float64(prompt)*at.in + float64(reply)*at.out
	}
	return e
}

// mostReply is the most tokens the reply to a request may hold: what it
// asks for, within what the models that may answer it write.
func mostReply(may []usage.CallsLike, asks int64) int64 {
	var writes int64
	for _, m := range may {
		for e := range provider.ServedModels().Named(m.Provider, m.Model) {
			writes = max(writes, int64(e.PublishedOutput()))
		}
	}
	switch {
	case writes == 0 && asks == 0:
		return provider.UnknownOutput
	case writes == 0 || asks > 0 && asks < writes:
		return asks
	}
	return writes
}

// named is the model a request names: without Claude Code's 1M mark (a
// longer input's tier is its tokens') and an effort of its own, "m:high" (a
// Claude Code tier, the gateway's askedAt).
func named(model string) string {
	model = strings.TrimSuffix(strings.TrimSpace(model), "[1m]")
	if m, e := provider.MemberEffort(model); e != "" && !strings.Contains(e, "+") {
		return m
	}
	return model
}

// groupOf is the id of the routing group the name ref asks for: one by its
// id, or a found one by the bare name the gateway asks it by first.
func groupOf(ref string) (gid string, ok bool) {
	if g, ok := provider.GroupFor(ref); ok {
		ref = g
	}
	return provider.GroupIDOf(ref)
}

// answering is the models that may answer a request for model: a group's
// members, or the one it resolves to or spells out ("<provider>/<model>");
// none for any other name (the gateway may still route it: a stand-in, an
// agent's own name for a model).
func answering(model string) (may []usage.CallsLike) {
	ref := named(model)
	if gid, ok := groupOf(ref); ok {
		_, ms, _ := provider.FindGroup(provider.GroupPrefix + gid)
		for _, m := range ms {
			may = append(may, usage.CallsLike{Provider: m.Provider.ID, Model: m.Model})
		}
		return may
	}
	if p, m, ok := provider.Resolve(ref); ok {
		return []usage.CallsLike{{Provider: p.ID, Model: m}}
	}
	if pid, m, ok := strings.Cut(ref, "/"); ok {
		return []usage.CallsLike{{Provider: pid, Model: m}}
	}
	return nil
}

// rate is a price in USD a token, of a request's input and of its reply.
type rate struct{ in, out float64 }

// dearer is the higher of r and o, in each.
func (r rate) dearer(o rate) rate { return rate{max(r.in, o.in), max(r.out, o.out)} }

// holdPrice is what a request for model is held at against a cost cap while
// its calls say nothing of what they cost (#8933): the price of the model
// the request reaches, at the tier tokens of input bill at, and the highest
// of them where it may reach several (a routing group's members, a bare
// name's ids at its provider).
//
// A model whose price isn't known, a name nothing here resolves (the
// gateway may still route it: a stand-in, an agent's own name for a
// model), and a request that names none (the chat page's and web_fetch's
// reads) are held at the highest price of any model the providers serve,
// and at unknownInputPrice and unknownOutputPrice when none of them has
// one. A lookup that fails is never a free call: a bare name held $0 and let
// a burst of concurrent calls through a cap.
func holdPrice(model string, tokens int64, now time.Time) rate {
	s := settings.Load()
	if p, ok := reachedPrice(s, model, tokens, now); ok {
		return p
	}
	most, found := rate{}, false
	for _, pr := range provider.ServedPricesAt(now) {
		most, found = most.dearer(rateAt(pr, tokens, now)), true
	}
	if found {
		return most
	}
	return rate{unknownInputPrice / 1e6, unknownOutputPrice / 1e6}
}

// reachedPrice is holdPrice for a model whose price it can tell: ok is
// false when model is empty, nothing resolves it, or a model it may reach
// has no known price.
func reachedPrice(s settings.Settings, model string, tokens int64, now time.Time) (rate, bool) {
	ref := named(model)
	if ref == "" {
		return rate{}, false
	}
	// a found group there is no group of now goes to one provider's model
	if gid, ok := groupOf(ref); ok {
		// whichever member answers: the dearest
		_, ms, ok := provider.FindGroup(provider.GroupPrefix + gid)
		if !ok || len(ms) == 0 {
			return rate{}, false
		}
		most := rate{}
		for _, m := range ms {
			p, ok := modelPrice(s, m.Provider.ID, []string{m.Model}, tokens, now)
			if !ok {
				return rate{}, false
			}
			most = most.dearer(p)
		}
		return most, true
	}
	p, m, found := provider.Resolve(ref)
	// "<provider>/<model>" priced by the id the request goes on by, as the
	// usage log prices it
	if pid, as, ok := strings.Cut(ref, "/"); ok && pid != "" && as != "" {
		if found && p.ID == pid {
			as = m
		}
		if pr, ok := modelPrice(s, pid, []string{as}, tokens, now); ok {
			return pr, true
		}
	}
	// a bare name, or one of a provider's that isn't priced so: the model
	// it resolves to, by each id its provider has for it
	if !found {
		return rate{}, false
	}
	var ids []string
	for _, id := range p.CountedAs(m).IDs {
		ids = append(ids, strings.TrimPrefix(id, p.ID+"/"))
	}
	return modelPrice(s, p.ID, ids, tokens, now)
}

// modelPrice is the highest price per token of provider pid's model by any
// of its ids that has a price; ok is false when none has.
func modelPrice(s settings.Settings, pid string, ids []string, tokens int64, now time.Time) (rate, bool) {
	most, found := rate{}, false
	for _, id := range ids {
		if pr, ok := provider.EffectivePriceAt(&s, pid, id, now); ok {
			most, found = most.dearer(rateAt(pr, tokens, now)), true
		}
	}
	return most, found
}

// rateAt is pr's price per token for a call of tokens input tokens made at
// now: at its peak hours' rate (Price.In) and at the tier that size bills
// at (Price.At).
func rateAt(pr catalog.Price, tokens int64, now time.Time) rate {
	pr = pr.In(now).At(int(min(tokens, 1<<31-1)))
	return rate{pr.Input / 1e6, pr.Output / 1e6}
}
