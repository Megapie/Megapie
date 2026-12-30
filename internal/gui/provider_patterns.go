package gui

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

type patternSaid struct {
	Pattern     string   `json:"pattern"`
	Clean       string   `json:"clean,omitempty"`
	Refused     string   `json:"refused,omitempty"`
	Error       string   `json:"error,omitempty"`
	Models      []string `json:"models"`
	Meant       string   `json:"meant,omitempty"`
	MeantModels []string `json:"meantModels,omitempty"`
}

func providerPatternsRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/provider/patterns", func(rw http.ResponseWriter, r *http.Request) {
		var ask struct {
			Patterns []string `json:"patterns"`
			// Provider, from a provider's editor: its patterns are read
			// over the models of its list the editor holds (Models), as
			// its picks take them (provider.ProviderPatternModels)
			Provider string `json:"provider"`
			Models   []struct {
				ID   string `json:"id"`
				Free bool   `json:"free"`
			} `json:"models"`
		}
		if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
			fail(rw, err)
			return
		}
		var listed []catalog.Model
		for _, m := range ask.Models {
			listed = append(listed, catalog.Model{ID: m.ID, Free: m.Free})
		}
		out := make([]patternSaid, 0, len(ask.Patterns))
		for _, p := range ask.Patterns {
			s := patternSaid{Pattern: p, Models: []string{}}
			clean, err := provider.CleanPattern(p)
			var id provider.NotPatternError
			switch {
			case errors.As(err, &id):
				s.Refused, s.Error = "id", err.Error()
			case err != nil:
				s.Refused, s.Error = "regexp", err.Error()
			case clean != "":
				s.Clean = clean
				if m, meant, mm := provider.ProviderPatternModels(ask.Provider, listed, clean); m != nil {
					s.Models = m
				} else {
					s.Meant, s.MeantModels = meant, mm
				}
				if provider.PatternTooSlow(clean) {
					s = patternSaid{Pattern: p, Models: []string{}, Refused: "regexp", Error: "it takes too long to match: MegaPie gave up on it"}
				}
			}
			out = append(out, s)
		}
		writeJSON(rw, map[string]any{"patterns": out})
	})
}
