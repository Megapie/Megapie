package redact

import (
	"net/netip"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/netguard"
)

const dottedIP = `(?:\d{1,3}\.){3}\d{1,3}`

var (
	reportEmail = lazyre.New(`[\pL\pN._%+'-]+@[\pL\pN-]+(?:\.[\pL\pN-]+)+`)
	reportHome  = lazyre.New(`(?i)([/\\]+(?:users|home|documents and settings)[/\\]+)[\pL\pN._@%+'-]+(?: [\pL\pN._@%+'-]+)*`)
	reportPhone = lazyre.New(`(?:\+[1-9](?:[ ()-]{0,2}\d){7,14}|\b(?:86[ -]?)?1[3-9]\d[ -]?\d{4}[ -]?\d{4}|\b\d{3}[- ]\d{3}[- ]\d{4})\b`)
	reportIP    = lazyre.New(`\b` + dottedIP + `\b|(?:[[:xdigit:]]{1,4}:[[:xdigit:]]{0,4}:|::)[[:xdigit:]:]*(?:\.\d{1,3}){0,3}`)
)

// Report masks personal details in the shareable output of route and doctor.
// Keep local addresses, ports and the part of a path that diagnoses the error.
func Report(s string) string {
	s = Scrub(s)
	if strings.ContainsAny(s, `/\`) {
		s = scrubMatches(reportHome, s, "$1"+Scrubbed)
	}
	if strings.Contains(s, "@") {
		s = scrubMatches(reportEmail, s, Scrubbed)
	}
	s = scrubMatches(reportPhone, s, Scrubbed)
	if !reportIP.MatchString(s) {
		return s
	}
	return reportIP.ReplaceAllStringFunc(s, func(word string) string {
		if addr, err := netip.ParseAddr(word); err == nil && netguard.Public(addr) {
			return Scrubbed
		}
		return word
	})
}
