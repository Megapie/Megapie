package sessions

import (
	"net/url"

	"path/filepath"
)

func sqliteURL(path, q string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: q}
	if len(u.Path) >= 2 && u.Path[1] == ':' {
		u.Path = "/" + u.Path
	}
	return u.String()
}
