package gateway

import "github.com/yetone/magpie/internal/provider"

func chatTokenField(p provider.Provider, to provider.Protocol, body []byte) []byte {
	if to != provider.Chat || !provider.OpenAIHost(provider.HostOf(p.Base(to))) {
		return body
	}
	out, _ := provider.WithTokenField(body, provider.CompletionTokField)
	return out
}
