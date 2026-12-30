package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/gateway"
)

// ServersConfig is the text to paste into an agent’s project file.
type ServersConfig struct {
	File    string   `json:"file"`
	Text    string   `json:"text"`
	Skipped []string `json:"skipped,omitempty"`
}

// ConfigOfServers uses the agent’s encoder in a temporary directory.
func ConfigOfServers(agent string, names []string) (*ServersConfig, error) {
	pf, ok := projectMCPFiles[agent]
	if !ok {
		return nil, fmt.Errorf("MegaPie knows of no file %s reads a project's MCP servers from", agent)
	}
	if len(names) == 0 {
		return nil, errors.New("no servers named")
	}
	mu.Lock()
	l, err := load()
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	tmp, err := appdir.MkdirTemp("", "magpie-mcp-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	f := &mcpFile{Path: filepath.Join(tmp, filepath.FromSlash(pf.rel)), Format: pf.format}
	out := &ServersConfig{File: pf.rel}
	put := 0
	// in the order a project's file has them
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		s := l.server(name)
		if s == nil {
			return nil, fmt.Errorf("no server called %s", name)
		}
		if f.supports(s) != nil {
			out.Skipped = append(out.Skipped, name)
			continue
		}
		if err := f.put(through(s, gateway.URL()), nil); err != nil {
			return nil, err
		}
		put++
	}
	if put == 0 {
		return out, nil
	}
	b, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	out.Text = string(b)
	return out, nil
}
