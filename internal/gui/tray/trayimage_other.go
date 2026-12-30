//go:build !darwin || !cgo

package tray

import "github.com/yetone/magpie/internal/gui"

// Only the Mac's menu bar draws the cards as an image (trayimage_darwin.go);
// other trays show the text.

func trayImageShow([]gui.TrayCell, []byte) bool { return false }

func trayImageFrame([]byte) bool { return false }

func trayImageHide() {}

func trayOwnClicks() {}
