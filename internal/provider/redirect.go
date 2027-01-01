package provider

import (
	"net/http"

	"github.com/yetone/magpie/internal/netguard"
)

func KeepsCredentials(next *http.Request, via []*http.Request) error {
	return netguard.KeepsCredentials(next, via)
}

func SameOrigin(scheme, host, toScheme, toHost string) bool {
	return netguard.SameOrigin(scheme, host, toScheme, toHost)
}

func Keyed(c *http.Client) *http.Client {
	return netguard.Keyed(c)
}
