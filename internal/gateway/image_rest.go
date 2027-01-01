package gateway

import (
	"strings"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func init() { provider.ImageRest = imageRestOf }

func imageRestOf(agent, user string, now time.Time) (time.Time, bool) {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	var last time.Time
	for k, r := range restingUntil.note {
		if r.agent != agent || !strings.EqualFold(r.user, user) || !strings.HasPrefix(r.Model, codexDrawerFamily) {
			continue
		}
		if until := restingUntil.m[k]; until.After(now) && until.After(last) {
			last = until
		}
	}
	return last, !last.IsZero()
}
