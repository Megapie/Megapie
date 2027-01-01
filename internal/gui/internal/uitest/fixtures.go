// Package uitest supplies fixtures shared by the application and tray tests.
package uitest

import (
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/netguard"
	"github.com/yetone/magpie/internal/provider"
)

// TrayCards are three cards as the Usage page has them: Claude and Codex
// with a 5-hour and a weekly window, and a plan with a balance.
func TrayCards() []provider.SubscriptionQuota {
	week, five := 7*24*time.Hour, 5*time.Hour
	return []provider.SubscriptionQuota{
		{Provider: "claude", Name: "Claude Code", Icon: "claude-color", User: "a@b.c", Windows: []provider.QuotaWindow{
			{Name: "Weekly", Used: 17.6, Span: week}, {Name: "5-hour", Used: 42.2, Span: five}}},
		{Provider: "codex", Name: "Codex", Icon: "codex-color", User: "x@y.z", Windows: []provider.QuotaWindow{
			{Name: "5-hour", Used: 8, Span: five}, {Name: "Weekly", Used: 100, Span: week}}},
		{Provider: "copilot", Name: "Copilot", Icon: "githubcopilot", Windows: []provider.QuotaWindow{
			{Name: "Premium", Used: 63}}},
		{Provider: "deepseek", Name: "DeepSeek", Icon: "deepseek-color", Balance: "¥12.30"},
	}
}

// AntigravityPools is an Antigravity card whose two pools each have a
// 5-hour and a weekly window: four windows, all set aside by routing.
func AntigravityPools() provider.SubscriptionQuota {
	week, five := 7*24*time.Hour, 5*time.Hour
	return provider.SubscriptionQuota{Provider: "antigravity", Name: "Antigravity", Icon: "antigravity-color", User: "someone@gmail.com",
		Windows: []provider.QuotaWindow{
			{Name: "Weekly", Pool: "Gemini", Used: 12, Span: week, Aside: true},
			{Name: "5 hours", Pool: "Gemini", Used: 40, Span: five, Aside: true},
			{Name: "Weekly", Pool: "Claude & GPT", Used: 63, Span: week, Aside: true},
			{Name: "5 hours", Pool: "Claude & GPT", Used: 100, Span: five, Aside: true},
		}}
}

func FreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// Answers says whether a magpie gateway answers on port p. Keep-alive is
// off: a moved gateway finishes the connections it has (Relisten), so a
// pooled one from the polls above would answer from the old port forever
// and say nothing about new connections to it.
func Answers(p int) bool {
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: netguard.Dial(nil)}}
	res, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/", p))
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
