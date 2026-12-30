package settings

import "testing"

// The archive on this computer's disk is this computer's own: sync, a
func TestRequestArchiveLocalIsThisComputers(t *testing.T) {
	from := Settings{RequestArchiveLocal: true}
	from.KeepOwn(Settings{})
	if from.RequestArchiveLocal {
		t.Fatalf("another computer's local archive came in: %+v", from)
	}
	from.KeepOwn(Settings{RequestArchiveLocal: true})
	if !from.RequestArchiveLocal {
		t.Fatalf("this computer's own was lost: %+v", from)
	}
}
