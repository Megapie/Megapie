package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A provider with no chat picks can still be selected for its media APIs.
func TestMediaGroupsKeepSelectNoneMembers(t *testing.T) {
	s, asked := mediaVendors(t, false)
	p, err := provider.Find("x")
	if err != nil {
		t.Fatal(err)
	}
	p.Models, p.NoModels = nil, true
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	for _, model := range mediaKindModels {
		orderedTestGroup(t, model, "x/"+model)
		ref := provider.GroupPrefix + provider.AutoGroupID(model)
		askMedia(t, s, model, ref)
		if got := asked(); got != "x" {
			t.Errorf("%s went to %q, want only x", ref, got)
		}
		if _, chat, _ := provider.FindGroup(ref); len(chat) != 0 {
			t.Errorf("%s chat group kept Select none: %+v", ref, chat)
		}
	}
	if _, ms, _ := mediaMembers("group/auto-embedding:not-an-embedding", catalog.ServesEmbedding); len(ms) != 0 {
		t.Errorf("an unserved id joined an embedding group: %+v", ms)
	}
}
