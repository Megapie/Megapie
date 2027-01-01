package gateway

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/provider"
)

// magpieSays begins the line of an error told to the agent that is
// magpie's own, after the vendor's: what magpie read of the error and
// what to do, kept apart from the vendor's words so a user can copy
// those as they were said, to the vendor (@gptchan404 on X).
const magpieSays = "\nMegaPie: "

// beforeMagpieSays is s up to that line, a magpie's or an older MegaPie's.
func beforeMagpieSays(s string) string {
	s, _, _ = strings.Cut(s, magpieSays)
	s, _, _ = strings.Cut(s, legacy.Mark(magpieSays))
	return s
}

// providerError is the provider's error message, with its name added only
// when the upstream did not already put that exact prefix on the message.
func providerError(p provider.Provider, fallback string, body []byte) string {
	return nameOnce(p, provider.APIError(body, fallback))
}

// nameOnce is msg, the provider's words, with the provider's name before
// them, unless the words already begin with that exact "<name>:": a
// plugin or relay that names itself was told "Google AI Studio: Google
// AI Studio: …" (#8184, plugins#1750). msg may be the error object a
// stream's error event held, as it was said: its message is what is
// looked at then.
func nameOnce(p provider.Provider, msg string) string {
	words := msg
	if t := strings.TrimSpace(msg); strings.HasPrefix(t, "{") && gjson.Valid(t) {
		for _, k := range []string{"message", "error.message"} {
			if m := gjson.Get(t, k); m.Type == gjson.String {
				words = m.String()
				break
			}
		}
	}
	if strings.HasPrefix(words, p.Name+":") {
		return msg
	}
	return p.Name + ": " + msg
}

// holdOf is the try's holdWriter under w and the writers wrapped around
// it, nil for none.
func holdOf(w http.ResponseWriter) *holdWriter {
	for w != nil {
		if h, ok := w.(*holdWriter); ok {
			return h
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		w = u.Unwrap()
	}
	return nil
}
