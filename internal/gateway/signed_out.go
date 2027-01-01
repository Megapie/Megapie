package gateway

// An account signed out in a pool (gaubeebangeel on X: "accounts that are
// signed out, or whose subscription has expired, still seem to get
// requests"): provider.SignedOut tells which ones are, by the marks their
// own code keeps. restLast puts each behind every other candidate, kept
// for when nothing else is left, so a mark that went stale is still
// asked; what puts one ahead after that passes one over as it does one
// resting (ruleFirst, laneMate, waitMate, convoBusy, keepAtOnce), and one
// signed out only once the request was planned goes behind the others as
// its turn comes (signedOutLast); a conversation that was on one goes on elsewhere (affineAt:
// "gone"), under Strict too, where it would only be refused; and a
// request one refuses goes on to the next at once, unrested
// (failureOf: failAuth), the others Strict left out included.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/yetone/magpie/internal/provider"
)

// signedOutBehind says whether order[i] is an account signed out while
// one that isn't leads: restLast put it behind every such one, and
// spreading a conversation, taking a turn or keeping one never brings it
// forward past them.
func signedOutBehind(order []Weighed, i int) bool {
	return i > 0 && i < len(order) && order[i].SignedOut && !order[0].SignedOut
}

// signedOutNow is whether c's account is marked signed out as this is read,
// not as the request's plan found it.
func signedOutNow(c *candidate) bool { return provider.SignedOut().Out(&c.p) }

// signedOutLast is cands with cands[i], about to be asked, behind all those
// after it, when its account was signed out since the request was planned
// (restLast put it behind then, had it known) and one after it isn't: a
// request waiting for a place while a plugin's account lapsed was still
// sent to it, refused on this computer in a millisecond, and only then
// went on (FarSignalX on X: 31 requests of a group, 41 such refusals in
// two minutes). behind holds those moved for this request already, each
// once. The rest of cands signed out, it stays, to be told so.
func signedOutLast(cands []candidate, i int, behind map[string]bool) ([]candidate, bool) {
	if i >= len(cands)-1 {
		return cands, false
	}
	c := cands[i]
	seat := c.laneSeat() + "|" + c.model
	signedOut := provider.SignedOut()
	if behind[seat] || !signedOut.Out(&c.p) || !someOf(cands[i+1:], func(m *candidate) bool { return !signedOut.Out(&m.p) }) {
		return cands, false
	}
	behind[seat] = true
	return append(slices.Delete(slices.Clone(cands), i, i+1), c), true
}

// saidSignedOut is a route's order with c's rows marked signed out, for the
// log and the Routing page to say why it was passed over (signedOutLast). A
// new slice, as the plan's own is shared.
func saidSignedOut(order []Weighed, c *candidate) []Weighed {
	order = slices.Clone(order)
	for i, w := range order {
		if w.ID == c.rest && w.Model == c.model {
			order[i].SignedOut = true
		}
	}
	return order
}

// signedOutReply is the 401 a request is answered with when its account
// couldn't be signed for, the account marked signed out by that (a
// refresh the vendor refused, a GitHub token refused at the trade): in
// the account's own words, without asking the vendor.
func signedOutReply(req *http.Request, why string) *http.Response {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{
		"message": why, "type": "authentication_error", "code": "signed_out",
	}})
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	return &http.Response{
		Status: "401 Unauthorized", StatusCode: http.StatusUnauthorized,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: h, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b)), Request: req,
	}
}
