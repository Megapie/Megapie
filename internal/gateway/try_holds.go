package gateway

// A planned turn counts against the account until its lane takes over.
// Every other exit, including skipping a candidate without sending, must
// return it before we can wait for the next candidate.
type tryHolds struct {
	planned, near, budget tryRelease
	leave                 func(kept bool)
	owner                 string
}

type tryRelease func()

func (f *tryRelease) release() {
	if *f != nil {
		(*f)()
		*f = nil
	}
}

// Finish after recording the usage so in-flight spending stays counted.
// Only the account that answered keeps the conversation.
func (h *tryHolds) finish(sessions *sessionSet, convo string, answered bool) {
	h.budget.release()
	h.planned.release()
	h.near.release()
	if h.leave != nil {
		h.leave(answered)
		if answered {
			sessions.movedFrom(convo, h.owner)
		}
		h.leave, h.owner = nil, ""
	}
}
