package gateway

import (
	"testing"
	"time"
)

func checkLinearTime(t *testing.T, what string, f func()) {
	t.Helper()
	start := time.Now()
	f()
	took := time.Since(start)
	t.Logf("%s took %v", what, took)
	if took > 3*time.Second {
		t.Errorf("%s took %v, want under 3s", what, took)
	}
}
