package gateway

import "github.com/yetone/magpie/internal/provider"

func withArkFlex(p provider.Provider, to provider.Protocol, path string, body []byte) []byte {
	if !p.Flex || countsTokens(path) || !p.ArkFlexAt(to) || topValue(body, tierField).Exists() {
		return body
	}
	return withServiceTier(body, provider.ArkFlexTier)
}
