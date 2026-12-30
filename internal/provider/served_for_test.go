package provider

import (
	"testing"
)

// A model of a provider kept to other agents (OnlyAgents) is served to
// them alone, unless a request for it goes on to a fallback the agent may
// use; a group passes such a member over.
func TestServedForAProviderKeptToOthers(t *testing.T) {
	refusesHome(t)
	want := func(agent string, served map[string]bool) {
		t.Helper()
		for ref, ok := range served {
			if e, got := ServedFor(agent, ref); got != ok || ok && e.ID != ref {
				t.Errorf("ServedFor(%s, %s) = %q, %v", agent, ref, e.ID, got)
			}
		}
	}
	if err := SetOnlyAgents("oc", []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	want("claude", map[string]bool{"oc/glm-5": true, "group/own": true, "group/mixed": true})
	want("droid", map[string]bool{"oc/glm-5": false, "group/own": false, "group/mixed": true, "acme/a": true})

	p, err := Find("oc")
	if err != nil {
		t.Fatal(err)
	}
	p.Fallback = []string{"acme/a"}
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	want("droid", map[string]bool{"oc/glm-5": true, "group/own": false, "group/mixed": true})
}
