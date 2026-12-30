package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestImageGroupRejectsChatMembers(t *testing.T) {
	fresh(t)
	other := drawingRelay(t, "other", "gpt-image-2.5")
	cpa := drawingRelay(t, "cpa", "gpt-image-2.5")
	chat := drawingRelay(t, "chat")
	const model = "gpt-image-2.5"
	orderedTestGroup(t, model, "cpa/"+model)
	group := provider.AutoGroupID(model)
	for _, member := range []string{"cpa/text", "chat/text"} {
		if err := provider.ConfigureGroup(group, []string{member, "cpa/" + model}, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid group member") {
			t.Fatalf("adding %s to the image group: %v", member, err)
		}
	}
	ref := provider.GroupPrefix + group
	if !GroupDraws(ref) {
		t.Fatalf("%s no longer draws after a rejected edit", ref)
	}
	const path = "/v1/images/generations"
	code, a, raw := postImages(t, New(), path, "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`)
	if code != 200 || a.Model != "cpa/gpt-image-2.5" {
		t.Fatalf("%s: %d %s", ref, code, raw)
	}
	if len(other.got(path)) != 0 || len(chat.got(path)) != 0 {
		t.Fatalf("another provider was asked: other %v, chat %v", other.got(path), chat.got(path))
	}
	if got := cpa.got(path); len(got) != 1 || !strings.Contains(got[0], `"model":"gpt-image-2.5"`) {
		t.Fatalf("the selected relay was asked %v", got)
	}
}
