//go:build !nogui

package tray

import (
	"time"

	"github.com/yetone/magpie/internal/gui"
)

// AskQuit is a Quit the user chose: at once while no agent is connected to
// the gateway this process serves or the user said not to ask, else the window comes up and asks
// (quitask.go). A second Quit within quitAgain of the question quits: the
// user has been told, and it is the way out should the window not show it.
func (h *host) AskQuit() {
	if gui.QuitAtOnce(h.quitAt.Load(), time.Now()) {
		h.Quit()
		return
	}
	h.quitAt.Store(time.Now().UnixNano())
	h.openBrowser("/?ask=quit" + h.query)
}
