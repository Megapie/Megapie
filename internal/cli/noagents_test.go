package cli

import (
	"strings"
	"testing"
)

// magpie ls on a computer with no agents (a server, a container: sppp on
// Discord) says how an agent on another computer connects, not only that
// none is here.
func TestListNoAgentsSaysAgentConfig(t *testing.T) {
	err := list(nil, true, 0)
	if err == nil || !strings.Contains(err.Error(), "megapie agent config <agent> --gateway") {
		t.Fatalf("no agents: %v", err)
	}
}
