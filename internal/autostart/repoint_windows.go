package autostart

import (
	"errors"

	"golang.org/x/sys/windows/registry"

	"github.com/yetone/magpie/internal/legacy"
)

// repoint rewrites MegaPie's Run value, under its old name too, when it opens from. Task Manager's
// switch for it is kept by the value's name, which stays.
func repoint(from, to string) error {
	k, err := openRunKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()
	// refresh gives it the new name: it knows this app's by the program
	if v, _, err := k.GetStringValue(legacy.RunValue); err == nil {
		if nv, ok := repointed(v, from, to); ok {
			return k.SetStringValue(legacy.RunValue, nv)
		}
	}
	v, err := readRunValue(k)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	nv, ok := repointed(v, from, to)
	if !ok {
		return nil
	}
	return k.SetStringValue(name, nv)
}
