package gwmw

// Caller is the agent a request came from, as the gateway records it:
// its id, the name people know it by, and the computers it came through
// when other magpies passed it on (the agent's first; empty for an agent
// on this computer). The same shape and value as a plugin's
// chat.headers input.caller, so a plugin reads one caller wherever it is
// told one.
type Caller struct {
	Agent string   `json:"agent"`
	Name  string   `json:"name"`
	Via   []string `json:"via"`
}
