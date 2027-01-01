package gateway

import (
	"testing"
	"time"
)

// untilState waits for ok to hold, as long as a loaded machine may need.
func untilState(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 30s for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const outage = `{"error":{"message":"upstream unavailable","type":"api_error"}}`
