package gui

import (
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/provider"
)

// redactProxyErr takes a user:password@ out of an error's text.
func redactProxyErr(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if strings.Contains(w, "://") && strings.Contains(w, "@") {
			q := strings.Trim(w, `"':,`)
			if r := netproxy.Redact(q); r != "" {
				words[i] = strings.Replace(w, q, r, 1)
			} else {
				words[i] = "[proxy]"
			}
		}
	}
	return strings.Join(words, " ")
}

func handleEgressCheck(rw http.ResponseWriter, r *http.Request) {
	if !provider.HasClaudeAccounts() {
		writeJSON(rw, egress.Result{State: egress.Unknown})
		return
	}
	writeJSON(rw, egress.Check(r.Context()))
}
