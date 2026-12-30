package provider

import "testing"

func TestPerModelLooksAllocateNothing(t *testing.T) {
	if raceOn {
		t.Skip("allocations are counted without -race")
	}
	// models no list prices: the names looked up stay on the stack
	for _, id := range []string{"gpt-5.5", "unknown-model-9"} {
		if n := testing.AllocsPerRun(50, func() { MakerPrice(id) }); n != 0 {
			t.Errorf("MakerPrice(%q) allocated %v times", id, n)
		}
	}

	p := Provider{ID: "r", Chat: "https://relay.invalid/v1", Anthropic: "https://relay.invalid"}
	if got := p.ModelTest(); got != "" {
		t.Fatalf("a relay's model test: %q", got)
	}
	if n := testing.AllocsPerRun(50, func() { p.ModelTest() }); n != 0 {
		t.Errorf("ModelTest allocated %v times", n)
	}
}
