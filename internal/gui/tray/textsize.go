package tray

import "math"

// panelMax keeps the panel a drop-down, not most of the screen: longer
// content (the usage of many accounts) scrolls in it (#124). The sizes are in points before zoom.
const panelWidth, panelMin, panelMax = 440, 220, 560

// zoomed is n logical points in the window's points at zoom z.
func zoomed(n int, z float64) int { return int(math.Round(float64(n) * z)) }

// zoomOf is the panel scale for a text size in percent; anything
// unset or out of reason is 1.
func zoomOf(percent int) float64 {
	if percent < 50 || percent > 300 {
		return 1
	}
	return float64(percent) / 100
}

// panelFrame is the panel's size, in points, for content scaled by z, never taller than room (the screen's height below the
// menu bar or above the taskbar; 0 when it isn't known).
func panelFrame(page int, z float64, room int) (w, h int) {
	top := zoomed(panelMax, z)
	if room > 0 && top > room {
		top = room
	}
	h = min(top, max(zoomed(panelMin, z), zoomed(page, z)))
	return zoomed(panelWidth, z), h
}
