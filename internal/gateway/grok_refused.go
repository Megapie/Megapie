package gateway

import (
	"encoding/json"
	"net/http"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// xaiConvLine is the line a magpie ends its error with when xAI refused a
// conversation there (refusedError, xaiHeldError): "magpie: xAI refused
// this conversation (permission-denied) via Grok", its code prefixed
// "safety filter: " when xAI's sentence said it was about the content.
var xaiConvLine = lazyre.New(`(?:^|\n)(?:MegaPie|magpie): xAI refused this conversation \((safety filter: )?([^)\s]+)\) via `)

func streamRefusal(p provider.Provider, code, msg string) string {
	body, _ := json.Marshal(map[string]string{"code": code, "error": msg})
	e := readError(body)
	if hint := p.TurnedAwayHint(http.StatusForbidden, e.words); hint != "" {
		return msg + " — " + hint
	}
	return msg
}
