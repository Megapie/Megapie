package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRestoredGroupUsesItsID(t *testing.T) {
	fresh(t)
	a := &keyed{}
	serveOn(t, "a", "ka", []string{"deepseek-flash", "ds-pro"}, a)
	if err := provider.RestoreGroups([]provider.Group{{ID: "fast-pool", Name: "DS Flash", Members: []string{"a/deepseek-flash"}, Routing: provider.Ordered}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func(model string) (int, string) {
		t.Helper()
		return postAs(t, s, "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	}
	for _, id := range []string{"group/fast-pool", "fast-pool"} {
		code, body := ask(id)
		if code != 200 {
			t.Fatalf("%s: %d %s", id, code, body)
		}
		if r := s.trace.routes[len(s.trace.routes)-1]; r.Group == nil || r.Group.ID != "fast-pool" {
			t.Fatalf("%s went to %+v, not the group", id, r.Group)
		}
	}
	for _, id := range []string{"DS Flash", "ds-flash"} {
		if code, body := ask(id); code != 404 || !strings.Contains(body, "knows no model") {
			t.Fatalf("%s: %d %s", id, code, body)
		}
	}
	// the model's own id stays the provider's, not the group's
	if code, body := ask("deepseek-flash"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group != nil {
		t.Fatalf("deepseek-flash: %d %s, group %+v", code, body, s.trace.routes[len(s.trace.routes)-1].Group)
	}

	// a group named as a model a provider serves leaves the model the provider's
	if err := provider.RestoreGroups([]provider.Group{{ID: "pro-pool", Name: "ds-pro", Members: []string{"a/deepseek-flash"}, Routing: provider.Ordered}}); err != nil {
		t.Fatal(err)
	}
	if code, body := ask("ds-pro"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group != nil {
		t.Fatalf("ds-pro: %d %s, group %+v", code, body, s.trace.routes[len(s.trace.routes)-1].Group)
	}
	if code, body := ask("group/pro-pool"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group == nil || s.trace.routes[len(s.trace.routes)-1].Group.ID != "pro-pool" {
		t.Fatalf("group/pro-pool: %d %s", code, body)
	}

	// a saved Chinese name is not kept either
	if err := provider.RestoreGroups([]provider.Group{{ID: "cn-pool", Name: "快速组", Members: []string{"a/ds-pro"}, Routing: provider.Ordered}}); err != nil {
		t.Fatal(err)
	}
	if code, body := ask("group/cn-pool"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group == nil || s.trace.routes[len(s.trace.routes)-1].Group.ID != "cn-pool" {
		t.Fatalf("group/cn-pool: %d %s", code, body)
	}
	for _, id := range []string{"快速组", "慢速组"} {
		if code, body := ask(id); code != 404 {
			t.Fatalf("%s: %d %s", id, code, body)
		}
	}

	// two groups saved under one name: each is still its own id, and the name names neither
	if err := provider.RestoreGroups([]provider.Group{{ID: "other-pool", Name: "DS Flash", Members: []string{"a/ds-pro"}, Routing: provider.Ordered}}); err != nil {
		t.Fatal(err)
	}
	if code, body := ask("DS Flash"); code != 404 || !strings.Contains(body, "knows no model") {
		t.Fatalf("a name two groups share: %d %s", code, body)
	}
	if code, body := ask("group/other-pool"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group == nil || s.trace.routes[len(s.trace.routes)-1].Group.ID != "other-pool" {
		t.Fatalf("group/other-pool: %d %s", code, body)
	}
	if code, body := ask("group/fast-pool"); code != 200 || s.trace.routes[len(s.trace.routes)-1].Group == nil || s.trace.routes[len(s.trace.routes)-1].Group.ID != "fast-pool" {
		t.Fatalf("group/fast-pool after the other: %d %s", code, body)
	}
}
