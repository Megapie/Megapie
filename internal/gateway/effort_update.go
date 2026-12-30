package gateway

// Codex sends such updates itself with its reasoning_effort_override
// feature on (0.162.1): an effort switched mid-thread (/model, then "s")
// leaves reasoning.effort at the thread's first and goes as a
// configuration_update after the turn's user message. The last one is the
// effort the request is asked at; read from the top alone, Routing showed
// medium for a thread switched to xhigh, and a vendor the items are taken
// out for (forVendor) or a translation was asked at medium (zzzkl3994 on
// Discord).

func effortUpdated(body []byte) string {
	raw := lastEffortUpdate(body)
	s, _ := stringBytes(raw)
	return string(s)
}

func lastEffortUpdate(body []byte) []byte {
	if !bodyHas(body, `"configuration_update"`) && !mayEscapeASCII(body) {
		return nil
	}
	var last []byte
	inputItems(body, func(it []byte) bool {
		if jsonStringIs(memberOrNil(it, "type"), "configuration_update") {
			if e := memberOrNil(memberOrNil(it, "reasoning"), "effort"); gjsonStr(e) != "" {
				last = e
			}
		}
		return true
	})
	return last
}
