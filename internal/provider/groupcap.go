package provider

// MemberCap is how many of the group's requests its member id may have
// in flight at once (Group.Caps, sloceanxc on X): 0 for no cap of its
// own. A member full at it is passed over for the next in the group's
// order with room, as a key or account full at its MaxConcurrency is;
// with every member full, the request waits as it would there.
func (g Group) MemberCap(id string) int { return max(g.Caps[id], 0) }
