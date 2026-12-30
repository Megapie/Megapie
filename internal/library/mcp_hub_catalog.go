package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/steady"
)

// hubCard keeps short descriptions. Agents need the complete, unfiltered
// tools/list, including inputSchema, even before the first call.
type hubCatalog struct {
	Key   string
	Says  serverSays
	Tools []map[string]json.RawMessage
}

func hubCatalogPath(name string) string {
	id := sha256.Sum256([]byte(cardsPath() + "\x00" + name))
	return filepath.Join(appdir.Cache(), "mcp-hub", fmt.Sprintf("%x.json", id))
}

func forgetHubCommand(name string) {
	hubPool.Lock()
	b := hubPool.m[name]
	delete(hubPool.m, name)
	hubPool.Unlock()
	if b != nil {
		b.stop()
	}
	forgetHubCatalog(hubCatalogPath(name))
}

func forgetHubCatalog(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("library: discarding MCP tool cache: %v", err)
	}
}

const maxHubCatalog = 16 << 20

func readHubCatalog(path, key string) *hubCatalog {
	fi, err := steady.Stat(path)
	if err == nil && fi.Size() > maxHubCatalog {
		return nil
	}
	var data []byte
	if err == nil {
		data, err = steady.ReadFile(path)
	}
	var saved hubCatalog
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("library: reading MCP tool cache: %v", err)
	}
	if err != nil || saved.Key != key || saved.Tools == nil {
		return nil
	}
	return &saved
}

func (c hubCatalog) save(path string) {
	if c.Tools == nil {
		c.Tools = []map[string]json.RawMessage{}
	}
	data, err := json.Marshal(c)
	if err == nil && len(data) > maxHubCatalog {
		forgetHubCatalog(path)
		return
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = steady.WriteFile(path, data, 0o600)
	}
	if err != nil {
		log.Printf("library: saving MCP tool cache: %v", err)
	}
}

func (b *backend) discover(ctx context.Context, first bool) ([]map[string]json.RawMessage, error) {
	if b.catalog == "" {
		b.use()
		defer b.done()
		return b.listAll(ctx)
	}
	// Only a digest of the launch configuration goes on disk.
	command, args, own := launchCmd(b.s)
	env, missing := expandAll(own)
	if len(missing) > 0 {
		return b.listAll(ctx)
	}
	launch, _ := json.Marshal([]any{b.key, command, args, env})
	key := fmt.Sprintf("%x", sha256.Sum256(launch))
	if first {
		if saved := readHubCatalog(b.catalog, key); saved != nil {
			b.mu.Lock()
			if b.conn == nil {
				b.says = saved.Says
			}
			b.mu.Unlock()
			return saved.Tools, nil
		}
	}
	ts, err := b.listAll(ctx)
	if err == nil {
		hubCatalog{Key: key, Says: b.said(), Tools: ts}.save(b.catalog)
	}
	return ts, err
}
