package provider

import (
	"bytes"
	"net/http"

	"github.com/yetone/magpie/internal/lazyre"
)

var (
	// LongLimitWords: a window longer than a minute, or a plan's own limit,
	// named in a 429.
	LongLimitWords = lazyre.New(`(?i)usage.?limit|(?:hit|reached) your .*limit|limit.{0,24}resets|per.?(hour|day|week|month)|\bhours?\b|hourly|daily|weekly|monthly|\b[rt]p[dh]\b|额度已用|用量|套餐|限额已用完|小时|每天|每日|每周|每月`)
	// urlWords: a link in an error, whose words are its path, not what the
	// vendor said: Azure's rate limit points to aka.ms/oai/quotaincrease
	urlWords = lazyre.New(`https?://\S+`)
)

// WithoutURLs removes URLs before matching error words, avoiding regex
// allocation when no URL scheme separator is present.
func WithoutURLs(b []byte) []byte {
	if !bytes.Contains(b, []byte("://")) {
		return b
	}
	return urlWords.ReplaceAll(b, nil)
}

// DashScope labels a TPM or TPS limit as quota (help.aliyun.com/zh/model-studio/error-code).
var dashScopeTokenRate = lazyre.New(`Allocated quota exceeded, please increase your quota limit|"(?:code|type)"\s*:\s*"insufficient_quota"`)

var freeAllocatedQuota = lazyre.New(`(?i)free allocated quota`)

func (p *Provider) tokenRateLimited(status int, words []byte) bool {
	return status == http.StatusTooManyRequests && p.DashScope() && dashScopeTokenRate.Match(words) &&
		!freeAllocatedQuota.Match(words) && !LongLimitWords.Match(WithoutURLs(words))
}
