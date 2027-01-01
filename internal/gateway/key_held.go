package gateway

import (
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func init() { provider.KeyHeld = keyHeldOf }

func keyHeldOf(p provider.Provider, k provider.KeyAccount, now time.Time) bool {
	if _, ok := restOf(p.ID + "#" + provider.KeyID(k.Key)); ok {
		return true
	}
	return keyCapHeld(&p, k, "", now) != nil || spendHeld(&p, k, now) != nil
}
