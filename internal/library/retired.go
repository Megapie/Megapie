package library

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/yetone/magpie/internal/edit"
)

func removedServer(s *Server) bool {
	return s != nil && (s.Bridge != "" || s.RetiredPlugin != "" || retiredTool(serverTool(s)))
}

func retiredTool(cmd string) bool {
	switch cmd {
	case "image", "vision", "memory", "mailbox", "browser", "sessions", "artifacts", "search", "web-search", "tools", "plugin-tools":
		return true
	}
	return false
}

func serverTool(s *Server) string {
	if s == nil {
		return ""
	}
	if ownServer(s) && len(s.Args) >= 2 {
		return s.Args[1]
	}
	if s.URL != "" {
		if u, err := url.Parse(s.URL); err == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1") {
			if cmd, ok := strings.CutPrefix(u.Path, "/mcp/magpie/"); ok && !strings.Contains(cmd, "/") {
				return cmd
			}
		}
	}
	return ""
}

func CleanRemovedServers() error {
	mu.Lock()
	defer mu.Unlock()
	savedMu.Lock()
	defer savedMu.Unlock()
	b, err := edit.Read(path())
	if err != nil || len(b) == 0 {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	changed, err := cleanRemovedSections(doc)
	if err != nil {
		return err
	}
	raw, ok := doc["mcp"]
	if !ok {
		raw = json.RawMessage("null")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	kept := entries[:0]
	for _, row := range entries {
		var s Server
		if err := json.Unmarshal(row, &s); err != nil {
			return err
		}
		if !removedServer(&s) {
			kept = append(kept, row)
		}
	}
	if len(kept) != len(entries) {
		doc["mcp"], err = json.Marshal(kept)
		if err != nil {
			return err
		}
	} else if !changed {
		return nil
	}
	b, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeLibrary(path(), append(b, '\n'))
}

func cleanRemovedSections(doc map[string]json.RawMessage) (bool, error) {
	discard := func(row map[string]json.RawMessage, fields ...string) bool {
		before := len(row)
		for _, key := range fields {
			delete(row, key)
		}
		return len(row) != before
	}
	retired := []string{"hooks", "env", "subagents", "commands", "rules"}
	changed := discard(doc, retired...)
	changed = discard(doc, "memory", "rtk", "bili", "ctxmode", "artifactsOffered", "artifactsWithdrawn", "bridgesOn", "bridgesOffered", "remoteAgents", "remoteSeen", "borrowOn", "borrowed", "away") || changed
	for _, key := range []string{"instructions", "mcp", "projects", "plugins", "applied"} {
		raw, ok := doc[key]
		if !ok {
			continue
		}
		var rows []map[string]json.RawMessage
		var row map[string]json.RawMessage
		var clients map[string]map[string]json.RawMessage
		var dst any
		switch key {
		case "instructions":
			dst = &row
		case "applied":
			dst = &clients
		default:
			dst = &rows
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return false, err
		}
		dirty := discard(row, "noMemory")
		for _, client := range clients {
			dirty = discard(client, retired...) || dirty
			dirty = discard(client, "artifactOwn") || dirty
		}
		for _, item := range rows {
			switch key {
			case "mcp":
				dirty = discard(item, "local", "shared") || dirty
			case "projects":
				dirty = discard(item, "subagents", "hooks", "agentFiles", "hookRecs", "pi", "piOff", "piNotCarried") || dirty
			default:
				dirty = discard(item, "subagents", "hooks", "commands") || dirty
			}
		}
		if dirty {
			data, err := json.Marshal(dst)
			if err != nil {
				return false, err
			}
			doc[key] = data
			changed = true
		}
	}
	return changed, nil
}
