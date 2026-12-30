package provider

// A group's member may name one account or key of its provider
// (EastonXvii on X): "codex/gpt-6-astra#<account>". A request routed to
// that member is sent on that account alone, never spilling over to the
// provider's others, and the next member takes over when it can't
// answer. Group.Accounts holds the whole group to a set of accounts, with
// no order between them; a member's own account puts each account where
// the user wants it in the group's order:
//
//	codex/gpt-6-astra#A → codex/gpt-6-astra#B → codex/gpt-6.1-sol#C
//
// The account is part of the member's id, last, after the effort, as the
// effort is (groupeffort.go): the same model on two accounts is two
// members, which rules, weights, fast, off and the trace tell apart, and
// the vendor is asked for the model's own id. A member without one goes
// over every account of its provider the group's Accounts allow, as
// before, so a group saved before reads the same.
//
// Kept, the account is its stable id (ResolveAccount: a signed-in
// account's, kept through renames, a key's fingerprint), so "#" and the
// id are what a member's id ends with; typed, it may be the name the
// account is shown by. No model id magpie has met has a "#" in it.

import (
	"strings"
)

// AccountMark puts a member's account after its model: "a/m:high#<id>".
const AccountMark = "#"

// MemberAccount splits a group's member into the member without its
// account and the account it names ("" for none): "a/m:high#x" is a/m:high
// on x. A group in the group ("group/<id>") is split too, for SaveGroup to
// refuse: its members name their own.
func MemberAccount(id string) (member, account string) {
	i := strings.LastIndex(id, AccountMark)
	if i <= 0 {
		return id, ""
	}
	acct := strings.TrimSpace(id[i+1:])
	if acct == "" || strings.Contains(acct, "/") {
		return id, ""
	}
	return id[:i], acct
}
