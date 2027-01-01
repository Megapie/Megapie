package gateway

import (
	"net/http"

	"testing"

	"github.com/coder/websocket"

	"github.com/yetone/magpie/internal/provider"
)

// silent is an upstream whose socket takes a turn and closes without a
// word, except one answers says to answer; its HTTP answers every turn.
func silent(answers func(socketTurn) bool) *fakeSocketBackend {
	f := &fakeSocketBackend{whole: true, closeWith: websocket.StatusTryAgainLater}
	f.frames = func(turn socketTurn) []string {
		if answers != nil && answers(turn) {
			return wholeReply(turn)
		}
		return nil
	}
	return f
}

func TestSocketDoesNotReplayClosedTurns(t *testing.T) {
	for _, mode := range []string{provider.SocketAuto, provider.SocketOn} {
		t.Run(mode, func(t *testing.T) {
			socketOn(t)
			f := silent(nil)
			_, asked := relaySocket(t, f, mode)
			for i := 1; i <= 4; i++ {
				r := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", relayPing)
				if posts, sockets := f.counts(); posts != 0 || sockets != i || int(asked.Load()) != i || r.Code != http.StatusBadGateway {
					t.Fatalf("turn %d: %d HTTP posts, %d socket turns, %d handshakes, status %d %.250s", i, posts, sockets, asked.Load(), r.Code, r.Body)
				}
			}
		})
	}
}
