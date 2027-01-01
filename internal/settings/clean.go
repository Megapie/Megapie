package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filememo"
)

func Clean() error {
	defer lockFile()()
	b, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &raw); err != nil {
		return fmt.Errorf("%s: %w", Path(), err)
	}
	if raw == nil {
		return fmt.Errorf("%s: settings must be an object", Path())
	}
	changed, err := cleanFields(raw)
	if err != nil || !changed {
		return err
	}
	b, err = json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	defer filememo.Forget()
	return edit.WriteAtomic(Path(), append(b, '\n'))
}

type fields = map[string]json.RawMessage

func validateFields(raw fields) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	var s Settings
	if err := DecodeStored(b, &s); err != nil {
		return err
	}
	s = s.normal()
	return s.validate()
}

func cleanFields(raw fields) (bool, error) {
	changed := false
	// Only repair a value if it fails on its own and removing it clears
	// that error in the complete file. A valid reference can need a sibling.
	for {
		err := validateFields(raw)
		if err == nil {
			return changed, nil
		}
		repaired := false
		for key, val := range raw {
			alone := validateFields(fields{key: val})
			if alone == nil || alone.Error() != err.Error() {
				continue
			}
			if key == "allowIPs" || key == "proxies" || strings.HasSuffix(strings.ToLower(key), "proxy") {
				continue
			}
			delete(raw, key)
			if next := validateFields(raw); next != nil && next.Error() == err.Error() {
				raw[key] = val
				continue
			}
			if len(val) > 0 && val[0] == '[' {
				var items []json.RawMessage
				if e := json.Unmarshal(val, &items); e != nil {
					return false, e
				}
				kept := items[:0]
				for _, item := range items {
					one, e := json.Marshal([]json.RawMessage{item})
					if e != nil {
						return false, e
					}
					if validateFields(fields{key: one}) == nil {
						kept = append(kept, item)
					}
				}
				if len(kept) == len(items) {
					raw[key] = val
					continue
				}
				if len(kept) > 0 {
					b, e := json.Marshal(kept)
					if e != nil {
						return false, e
					}
					raw[key] = b
				}
			}
			repaired, changed = true, true
			break
		}
		if !repaired {
			return false, fmt.Errorf("cannot isolate invalid setting in %s: %w", Path(), err)
		}
	}
}
