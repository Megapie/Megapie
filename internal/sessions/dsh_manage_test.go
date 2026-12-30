package sessions

import (
	"os"
	"path/filepath"

	"time"
)

func ageDsh(home string) {
	old := time.Now().Add(-24 * time.Hour)
	filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}
