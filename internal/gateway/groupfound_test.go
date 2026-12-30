package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestSimpleGroupOffDoesNotRedirect(t *testing.T) {
	fresh(t)
	a, b := &keyed{}, &keyed{}
	serveOn(t, "a", "ka", []string{"m"}, a)
	serveOn(t, "b", "kb", []string{"m"}, b)
	s := New()
	for _, on := range []bool{true, false} {
		if err := provider.ConfigureGroup("auto-m", nil, nil, &on); err != nil {
			t.Fatal(err)
		}
		a.tried, b.tried = nil, nil
		status, body := postAs(t, s, "", `{"model":"group/auto-m","messages":[{"role":"user","content":"hi"}]}`)
		if on && (status != 200 || len(a.tried)+len(b.tried) != 1) || !on && (status < 400 || len(a.tried)+len(b.tried) != 0) {
			t.Fatalf("enabled %t, status %d, reply %s, requests %v %v", on, status, body, a.tried, b.tried)
		}
	}
}

// An agent set to a group magpie found keeps it while the user switches
// one of its two providers off for a while: the request is the group's,
// answered by the provider still on, not refused as a model magpie
// doesn't know, and the other is asked again once it is back on.
func TestFoundGroupWithAProviderOff(t *testing.T) {
	fresh(t)
	a, b := &keyed{}, &keyed{}
	serveOn(t, "a", "ka", []string{"m"}, a)
	serveOn(t, "b", "kb", []string{"m"}, b)
	on := true
	if err := provider.ConfigureGroup("auto-m", nil, nil, &on); err != nil {
		t.Fatal(err)
	}
	s := New()
	if err := provider.SetOff("a", true); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"group/auto-m", "m"} {
		a.tried, b.tried = nil, nil
		code, body := postAs(t, s, "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if code != 200 || !strings.Contains(body, "from kb") || len(a.tried) != 0 {
			t.Fatalf("%s with a off: %d %s, a tried %v", model, code, body, a.tried)
		}
		if r := s.trace.routes[len(s.trace.routes)-1]; r.Group == nil {
			t.Fatalf("%s with a off, not routed as the group: %+v", model, r)
		}
	}
	if err := provider.SetOff("a", false); err != nil {
		t.Fatal(err)
	}
	// another conversation, so b's answer to the one above doesn't hold it
	if code, body := postAs(t, s, "", `{"model":"group/auto-m","messages":[{"role":"user","content":"a new one"}]}`); code != 200 || !strings.Contains(body, "from ka") {
		t.Fatalf("a on again: %d %s", code, body)
	}
}

func selectTestGroups(on bool) error {
	for _, g := range provider.Groups() {
		if strings.HasPrefix(g.ID, "auto-") && g.Disabled == on {
			if err := provider.ConfigureGroup(g.ID, nil, nil, &on); err != nil {
				return err
			}
		}
	}
	return nil
}
