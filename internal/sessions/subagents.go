package sessions

import (
	"database/sql"
	"encoding/json"

	"os"

	"strings"
	"sync"
)

// ccSubMeta is what Claude Code's agent-<id>.meta.json beside a subagent's
// file says of it.
type ccSubMeta struct {
	AgentType     string `json:"agentType"`
	Description   string `json:"description"`
	ParentAgentID string `json:"parentAgentId"`
}

// ccMeta reads the meta file of the Claude Code subagent whose file p is.
// One read is kept: Claude Code writes it as it starts the subagent. One
// not there yet is read again.
func ccMeta(p string) ccSubMeta {
	// kept by p, the subagent file's own path, which the session listing
	// holds already: the meta file's name, made again for every look-up,
	// was one more ~200-byte string kept for each of ~5k subagents
	if v, ok := ccMetas.Load(p); ok {
		return v.(ccSubMeta)
	}
	m, ok := readCCMeta(p)
	if !ok {
		return ccSubMeta{}
	}
	ccMetas.Store(p, m)
	return m
}

// readCCMeta reads the meta file beside the subagent file p; false when
// it isn't there or isn't JSON.
func readCCMeta(p string) (ccSubMeta, bool) {
	b, err := os.ReadFile(strings.TrimSuffix(p, ".jsonl") + ".meta.json")
	if err != nil {
		return ccSubMeta{}, false
	}
	var m ccSubMeta
	if json.Unmarshal(b, &m) != nil {
		return ccSubMeta{}, false
	}
	m.AgentType = m.AgentType[:min(len(m.AgentType), 128)]
	m.ParentAgentID = m.ParentAgentID[:min(len(m.ParentAgentID), 128)]
	m.Description = title(m.Description)
	return m, true
}

var ccMetas sync.Map // subagent file path → ccSubMeta

func (s ocV2DB) agentOf(sid string) string {
	var a sql.NullString
	if s.db.QueryRow(`SELECT agent FROM session_v2 WHERE id = ?`, sid).Scan(&a) != nil {
		return ""
	}
	return a.String[:min(len(a.String), 128)]
}
