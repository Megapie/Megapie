package access

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestGroupMembersRespectTheCallingKey(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	g := provider.Group{ID: "shared", Keys: []string{"owner"}}
	ms := []provider.Member{
		{ID: "a/m", Provider: provider.Provider{ID: "a"}, Model: "m"},
		{ID: "b/m", Provider: provider.Provider{ID: "b"}, Model: "m"},
	}
	who := Identity{KeyID: "client", Models: []string{"group/shared"}}
	if who.AllowsGroup(&g, ms) || len(who.AllowedMembers(&g, ms)) != 0 {
		t.Error("naming the group overrode its key binding")
	}
	who.Issuer = &Identity{KeyID: "owner"}
	who.Spent = []SpentScope{{Models: []string{"a/*"}}}
	allowed := who.AllowedMembers(&g, ms)
	if !who.AllowsGroup(&g, ms) || len(allowed) != 1 || allowed[0].ID != "b/m" {
		t.Error("an issued key should retain only the unspent member")
	}
	if who.AllowsModel(&ms[1].Provider, "m") {
		t.Error("a group grant also permitted a direct call")
	}
	if ms[0].ID != "a/m" || ms[1].ID != "b/m" {
		t.Error("filtering changed the shared member list")
	}
}
