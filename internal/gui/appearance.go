package gui

import (
	_ "embed"
	"net/http"

	"github.com/yetone/magpie/internal/settings"
)

//go:embed contrast.css
var contrastCSS string

// contrastFollowCSS is contrastCSS left to the system: magpie's own look
// draws it only while the system asks for more contrast.
var contrastFollowCSS = "@media (prefers-contrast: more){\n" + contrastCSS + "}\n"

func lookCSS(s settings.Settings) string {
	switch s.Contrast {
	case settings.ContrastMore:
		return contrastCSS
	case "":
		return contrastFollowCSS
	}
	return ""
}

func appearanceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/appearance/css", func(rw http.ResponseWriter, r *http.Request) {
		s := settings.Load()
		writeJSON(rw, map[string]any{"css": lookCSS(s), "key": s.Contrast})
	})
}
