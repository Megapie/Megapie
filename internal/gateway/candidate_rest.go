package gateway

func spentRest(c *candidate) bool {
	r, ok := c.resting()
	return ok && (r.Why == failQuota || r.Why == failCredit)
}

// rests says whether c rests now, or its account is signed out, as
// restLast will find: either way it takes no turn.
func (c *candidate) rests() bool {
	if signedOutNow(c) {
		return true
	}
	if _, ok := restOf(c.restKey()); ok {
		return true
	}
	if c.restID() != c.restKey() {
		_, ok := restOf(c.restID())
		return ok
	}
	return false
}
