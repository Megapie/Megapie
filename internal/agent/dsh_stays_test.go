package agent

import (
	"os"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// Goodwu on Discord: 自定义模型组还会在3个provider之间变化，这让dsh的subagent
// 会找不到模型. A routing group went on the route of the API its members
// found that minute were best on, so a member whose provider went off moved
// the group to another of magpie's routes, and a dsh subagent naming it by
// route and id lost it. It stays on the route it was written to, until the
// user sets the API its members are asked on, and a protocol picked for
// every model outranks it while picked.
func TestDshGroupStaysOnItsRoute(t *testing.T) {
	home, web := dshGroupRouteHome(t, "0.2.2-rc.5")
	a := dsh(home)
	on := func(want string) {
		t.Helper()
		if err := a.Sync(); err != nil {
			t.Fatal(err)
		}
		if route, _ := dshRouteEntry(t, web, "group/mixed"); route != want {
			b, _ := os.ReadFile(web)
			t.Fatalf("group/mixed on %q, want %q:\n%s", route, want, b)
		}
	}
	off := func(off bool) {
		t.Helper()
		if err := provider.SetOff("deepseek", off); err != nil {
			t.Fatal(err)
		}
	}
	// relay's Gemini 4 and DeepSeek share Chat alone
	on("megapie")

	// DeepSeek off: the one member left is best on Messages
	off(true)
	on("megapie")

	// a protocol picked for every model takes it while picked, and the
	// route it was kept on comes back with the pick gone
	if err := a.Field("protocol").Set(openCodeMessages); err != nil {
		t.Fatal(err)
	}
	on("megapie-anthropic")
	if err := a.Field("protocol").Set(""); err != nil {
		t.Fatal(err)
	}
	on("megapie")
	off(false)
	on("megapie")

	// DeepSeek given its Messages URL is no API set
	p, err := provider.Find("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	p.Anthropic = "https://api.deepseek.com/anthropic"
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "deeps", Name: "Deeps", Members: []string{"deepseek/pro", "deepseek/flash"}}); err != nil {
		t.Fatal(err)
	}
	on("megapie")
	deeps := func(want string) {
		t.Helper()
		if route, _ := dshRouteEntry(t, web, "group/deeps"); route != want {
			b, _ := os.ReadFile(web)
			t.Fatalf("group/deeps on %q, want %q:\n%s", route, want, b)
		}
	}
	deeps("megapie")

	// the user setting the API its members are asked on moves it (cxzlw
	// on Discord: DeepSeek and its groups are best on Messages in dsh);
	// group/mixed, whose members differ on asking adaptively, stays on
	// Chat
	for _, ref := range []string{"deepseek/pro", "deepseek/flash"} {
		if err := providertest.SetModelAPI(ref, "anthropic"); err != nil {
			t.Fatal(err)
		}
	}
	on("megapie")
	deeps("megapie-anthropic")
	// and there it stays, back after DeepSeek was off (and the group
	// with it)
	off(true)
	on("megapie")
	off(false)
	on("megapie")
	deeps("megapie-anthropic")
}

// A dsh home magpie wrote before it kept routes (no dsh-routes.json) keeps
// each model on the route its files have it on, though the route worked
// out now is another.
func TestDshStaysOnTheRouteItsFilesHave(t *testing.T) {
	home, web := dshGroupRouteHome(t, "0.2.2-rc.5")
	if route, _ := dshRouteEntry(t, web, "group/mixed"); route != "megapie" {
		t.Fatalf("group/mixed on %q", route)
	}
	// as an older magpie left it
	if err := os.Remove(dshStaysPath()); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetOff("deepseek", true); err != nil {
		t.Fatal(err)
	}
	if err := dsh(home).Sync(); err != nil {
		t.Fatal(err)
	}
	if route, _ := dshRouteEntry(t, web, "group/mixed"); route != "megapie" {
		b, _ := os.ReadFile(web)
		t.Fatalf("group/mixed moved to %q:\n%s", route, b)
	}
}

// cxzlw on Discord: DeepSeek is best asked on Messages in dsh. Setting the
// API a model is asked on (magpie model api, the provider editor) moves it
// to that route, and the rest stay.
func TestDshModelMovesToTheAPISetForIt(t *testing.T) {
	home, _, web := dshProtocolHome(t)
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com/v1", Anthropic: "https://api.deepseek.com/anthropic", Key: "k", Models: []string{"pro", "flash"}}); err != nil {
		t.Fatal(err)
	}
	a := dsh(home)
	if err := a.Field("model").Set("megapie/deepseek/flash"); err != nil {
		t.Fatal(err)
	}
	flash, _ := dshRouteEntry(t, web, "deepseek/flash")
	if route, _ := dshRouteEntry(t, web, "deepseek/pro"); route != "megapie" || flash != "megapie" {
		b, _ := os.ReadFile(web)
		t.Fatalf("deepseek/pro on %q, flash on %q:\n%s", route, flash, b)
	}
	if err := providertest.SetModelAPI("deepseek/pro", "anthropic"); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if route, _ := dshRouteEntry(t, web, "deepseek/pro"); route != "megapie-anthropic" {
		b, _ := os.ReadFile(web)
		t.Fatalf("deepseek/pro on %q after its API was set:\n%s", route, b)
	}
	if route, _ := dshRouteEntry(t, web, "deepseek/flash"); route != "megapie" {
		t.Fatalf("deepseek/flash moved to %q", route)
	}
}
