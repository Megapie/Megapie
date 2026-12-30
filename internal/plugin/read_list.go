package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/yetone/magpie/internal/lastgood"
)

// ReadList is plugins.json, or an error when it couldn't be read or
// parsed: the plugins installed are then unknown, never none. No file is
// no plugin.
func ReadList() (List, error) {
	b, err := lastgood.Read(listPath(), lastgood.JSON)
	if errors.Is(err, fs.ErrNotExist) {
		return List{}, nil
	}
	if err != nil {
		return List{}, err
	}
	var l List
	if err := json.Unmarshal(b, &l); err != nil {
		return List{}, fmt.Errorf("%s: %w", listPath(), err)
	}
	return l, nil
}
