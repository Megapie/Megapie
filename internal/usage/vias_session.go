package usage

import (
	"slices"

	"github.com/yetone/magpie/internal/sessions"
)

// OfSession is what the gateway sent a listed session's calls to, under
// the first of the keys it goes by (sessions.GatewayKeys) that has any.
func (x ViaIndex) OfSession(s sessions.Session) []Via {
	return slices.Clone(x.SeenOf(&s))
}
