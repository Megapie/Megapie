package gateway

import "github.com/yetone/magpie/internal/settings"

func HidesRequestText() bool {
	s, err := settings.RefChecked()
	return err != nil || !s.RequestArchiveLocal
}

// dropBodies lets go of every request body the trace keeps for its text,
// and of the pictures they held.
func (t *trace) dropBodies() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range t.bodies {
		letGoImages(b.images)
	}
	clear(t.bodies)
	t.bodies = nil
}

func (c *Call) forgetText() {
	c.RequestBody, c.ResponseBody = "", ""
	c.RequestTruncated, c.ResponseTruncated = false, false
}

// forgetRingText takes the bodies out of every call in the Recent-calls
// ring; s.mu is held.
func (s *Server) forgetRingText() {
	for i := range s.recent {
		s.recent[i].forgetText()
	}
}

// ForgetRequestText lets go of every request's content magpie keeps in
// memory: the trace's bodies and the ring's.
func (s *Server) ForgetRequestText() {
	s.trace.dropBodies()
	s.mu.Lock()
	s.forgetRingText()
	s.mu.Unlock()
}
