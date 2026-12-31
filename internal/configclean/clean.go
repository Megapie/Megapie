package configclean

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// Run takes what MegaPie no longer has out of its own files. A folder that is
// still magpie's keeps it: the user may go on with magpie.
func Run() error {
	if appdir.Magpies() {
		return nil
	}
	return errors.Join(
		settings.Clean(),
		library.CleanRemovedServers(),
		pluginrt.Clean(),
		plugin.CleanUnsupported(),
		cleanJSON(provider.Path(), false, "searches", "searchesSet", "searchesCarried", "quietSearchesDropped"),
		cleanJSON(access.Path(), true, "redact", "skydiveMinutes"),
	)
}

func cleanJSON(path string, list bool, keys ...string) error {
	lock := filelock.Mutex{Path: func() string { return path + ".lock" }}
	lock.Lock()
	defer lock.Unlock()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	type object = map[string]json.RawMessage
	var rows []object
	if list {
		err = json.Unmarshal(b, &rows)
	} else {
		rows = make([]object, 1)
		err = json.Unmarshal(b, &rows[0])
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	changed := false
	if list {
		retired, err := access.RetiredKeys()
		if err != nil {
			return err
		}
		var parsed []access.Key
		if err := json.Unmarshal(b, &parsed); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		kept := rows[:0]
		for i, row := range rows {
			if retired(parsed[i]) {
				changed = true
				continue
			}
			kept = append(kept, row)
		}
		rows = kept
	}
	for _, row := range rows {
		for _, key := range keys {
			if _, ok := row[key]; ok {
				delete(row, key)
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	var value any = rows
	if !list {
		value = rows[0]
	}
	b, err = json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return edit.WriteAtomic(path, append(b, '\n'))
}
