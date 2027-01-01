package gateway

import (
	"slices"
)

// A routeWalk owns the order of a single request. The planned order stays
// available for the trace and for affinity even when a try changes the rest.
type routeWalk struct {
	queue   routeQueue
	choices []candidate
	next    int
}

func (w *routeWalk) more() bool { return w.next < len(w.choices) }

func (w *routeWalk) take() (int, candidate) {
	i := w.next
	w.next++
	return i, w.choices[i]
}

func (w *routeWalk) left() []candidate { return w.choices[w.next:] }

func (w *routeWalk) reconsiderOrder() { w.next-- }

func (w *routeWalk) replace(left []candidate) {
	w.choices = append(slices.Clip(w.choices[:w.next]), left...)
}

func (w *routeWalk) giveWay(i, to int, c *candidate) {
	w.choices = movedTo(w.choices, i, to, c)
	w.reconsiderOrder()
}

func (w *routeWalk) preferFree(s *Server, i int, c *candidate, busyAt int) bool {
	if busyAt > i {
		w.choices = movedTo(w.choices, busyAt, i, &w.choices[busyAt])
		w.reconsiderOrder()
		return true
	}
	if j := s.laneMate(w.choices, i, w.queue.group, w.queue.gaveWay); j > i {
		w.queue.gaveWay[c.laneSeat()] = true
		w.giveWay(i, j, c)
		return true
	}
	return false
}
