package gateway

import (
	"encoding/json"
	"strings"
)

const fetchCardMark = "srvtoolu_magpiefetch_"
const srvtoolPrefix = "srvtoolu_"

// ownCardID says id is one magpie minted for a card it showed an
// Anthropic client: a web_fetch card's (fetchCardMark), or a web_search
// card's, srvtoolu_ and newID's 24 lowercase hex digits (anthropic.go's
// KSearch). Anthropic's own srvtoolu_ ids are base62 ("srvtoolu_01…"),
// so a real web_search or web_fetch of Anthropic's goes on as it came.
func ownCardID(id string) bool {
	if strings.HasPrefix(id, fetchCardMark) {
		return true
	}
	hex, ok := strings.CutPrefix(id, srvtoolPrefix)
	if !ok || len(hex) != 24 {
		return false
	}
	for _, c := range []byte(hex) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// A client that replays server tool blocks only to Anthropic's own host
// (Kelivo 1.3.9's claude_history.dart, through a relay such as new-api)
// sends a card back as a call of its own: a tool_use with the card's id
// and name, then a user tool_result with the card's content cut to 4000
// characters (ab18x on Discord). Read as the client's own call, it was a
// history no run of the Claude subscription had had, so a new Claude Code
// started from the transcript with only the cut cards, and every
// translated upstream was told a call of a tool it was never offered.
// The pair is nothing, as the card it was is (ownCardCall, readAdvised,
// ownCardsOut). The advisor's call is never one: its ids are srvtoolu_
// too (advisor_serve.go), and it is magpie's tool the model calls.

// ownCardCall says a client tool_use named name with id is a card magpie
// showed, sent back as the client's own call.
func ownCardCall(name, id string) bool {
	return name != advisorTool && ownCardID(id)
}

type srvBlock struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	ToolUseID string `json:"tool_use_id"`
}

// dropSrvBlocks removes blocks selected by drop from an Anthropic Messages
// body's messages array, dropping any message left empty. Fast-exits byte for
// byte when body contains no srvtoolu_ prefix or no block matches, leaving
// untouched messages and every other top-level field byte for byte as sent.
func dropSrvBlocks(body []byte, drop func(srvBlock) bool) []byte {
	if !bodyHas(body, srvtoolPrefix) {
		return body
	}
	var msgs []json.RawMessage
	raw, found, ok := topMember(body, "messages")
	if !ok || !found || decodeJSONView(raw, &msgs) != nil {
		return body
	}
	out := make([]json.RawMessage, 0, len(msgs))
	changed := false
	for _, m := range msgs {
		var msg struct {
			Content json.RawMessage `json:"content"`
		}
		var content []json.RawMessage
		if !bodyHas(m, srvtoolPrefix) || decodeJSONView(m, &msg) != nil || decodeJSONView(msg.Content, &content) != nil {
			out = append(out, m)
			continue
		}
		var kept []json.RawMessage
		for _, b := range content {
			var bl srvBlock
			if decodeJSONView(b, &bl) == nil && drop(bl) {
				continue
			}
			kept = append(kept, b)
		}
		if len(kept) == len(content) {
			out = append(out, m)
			continue
		}
		changed = true
		if len(kept) == 0 {
			continue
		}
		encKept, err := marshalPlain(kept)
		if err != nil {
			return body
		}
		out = append(out, withTopValue(m, "content", encKept))
	}
	if !changed {
		return body
	}
	arr, err := marshalPlain(out)
	if err != nil {
		return body
	}
	return withTopValue(body, "messages", arr)
}

// ownCardsOut is a Messages request, relayed as the client wrote it,
// without the cards magpie gave it, which no upstream ran or was offered:
// a server_tool_use (never the advisor's), web_search_tool_result or
// web_fetch_tool_result block of an ownCardID id, and a card sent back as
// a client call (ownCardCall) with the tool_result answering it. A body
// with none comes back byte for byte, and a message with none as it came;
// a message left with nothing goes.
func ownCardsOut(body []byte) []byte {
	gone := map[string]bool{} // the cards sent back as calls
	return dropSrvBlocks(body, func(bl srvBlock) bool {
		switch bl.Type {
		case "server_tool_use", "tool_use":
			if !ownCardCall(bl.Name, bl.ID) {
				return false
			}
			if bl.Type == "tool_use" {
				gone[bl.ID] = true
			}
			return true
		case "web_search_tool_result", "web_fetch_tool_result":
			return ownCardID(bl.ToolUseID)
		case "tool_result":
			return gone[bl.ToolUseID]
		}
		return false
	})
}
