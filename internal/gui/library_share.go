package gui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/libshare"
	"github.com/yetone/magpie/internal/stats"
)

type libShareBody struct {
	Kind string        `json:"kind"`
	Name string        `json:"name"` // the rule's name, or the set's id
	Meta libshare.Meta `json:"meta"` // publish: what the user says of it
	ID   string        `json:"id"`   // get, like: the shared item's id
	On   bool          `json:"on"`   // like: liked, or not
	// list: the market's order ("top", "new"), search and page
	Sort string `json:"sort"`
	Q    string `json:"q"`
	Page int    `json:"page"`
}

func libShareRoutes(mux *http.ServeMux) {
	// what is shared from here and imported, for the rows' tags: a read,
	// asked when the Instructions tab is drawn
	mux.HandleFunc("GET /api/library/share/state", func(rw http.ResponseWriter, r *http.Request) {
		s := sections.Current()
		if !s.Allows(libshare.Instructions) {
			http.NotFound(rw, r)
			return
		}
		writeJSON(rw, shareState(s))
	})
	mux.HandleFunc("POST /api/library/share/{action}", func(rw http.ResponseWriter, r *http.Request) {
		var b libShareBody
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			fail(rw, err)
			return
		}
		s := sections.Current()
		if b.Kind != libshare.Instructions || !s.Allows(b.Kind) {
			http.NotFound(rw, r)
			return
		}
		ctx := r.Context()
		switch r.PathValue("action") {
		case "public":
			// what Share… would send, for the user to see before it goes
			it, err := libshare.Public(b.Kind, b.Name)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, map[string]any{"item": it})
		case "publish":
			m, err := libshare.Publish(ctx, b.Kind, b.Name, b.Meta)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, map[string]any{"published": m, "state": shareState(s)})
		case "unpublish":
			if err := libshare.Unpublish(ctx, b.Kind, b.Name); err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, map[string]any{"state": shareState(s)})
		case "list":
			m, err := libshare.List(ctx, b.Kind, b.Sort, b.Q, b.Page)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, m)
		case "get":
			p, err := libshare.Fetch(ctx, b.Kind, b.ID)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, p)
		case "like":
			install, err := stats.InstallID()
			if err != nil {
				fail(rw, err)
				return
			}
			n, err := libshare.Like(ctx, install, b.ID, b.On)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, map[string]any{"likes": n, "liked": libshare.Now().Liked})
		default:
			http.NotFound(rw, r)
		}
	})
}

func shareState(s sections.State) libshare.State {
	st := libshare.Now()
	for key := range st.Shared {
		if kind, _, _ := strings.Cut(key, ":"); !s.Allows(kind) {
			delete(st.Shared, key)
		}
	}
	for key := range st.From {
		if kind, _, _ := strings.Cut(key, ":"); !s.Allows(kind) {
			delete(st.From, key)
		}
	}
	return st
}

// setFromMarket adds shared set id from usemagpie.ai to the library as a
// set of its own, and records where it came from.
func setFromMarket(ctx context.Context, id string) (*library.Result, error) {
	p, err := libshare.Fetch(ctx, libshare.Instructions, id)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Item.Instructions.Name)
	if name == "" {
		name = strings.TrimSpace(p.Title)
	}
	var subs []library.SharedSub
	if len(p.Item.Instructions.Subs) > 0 {
		subs = make([]library.SharedSub, len(p.Item.Instructions.Subs))
		for i, s := range p.Item.Instructions.Subs {
			subs[i] = library.SharedSub{Name: s.Name, Text: s.Text}
		}
	}
	sid, res, err := library.AddSet(name, p.Item.Instructions.Text, subs...)
	if err != nil {
		return nil, err
	}
	shareNote(libshare.Imported(libshare.Key(libshare.Instructions, sid), p))
	return res, nil
}

// shareNote logs what keeping a record of sharing couldn't: the change
// to the library itself is made, so it is not failed for it.
func shareNote(err error) {
	if err != nil {
		log.Printf("library: shared-library.json: %v", err)
	}
}

// libGone is a shared rule or set usemagpie.ai doesn't have, sharing off
// here, or text holding a secret, as fail says it: a code, and the words
// the page says it in, a key of the library's i18n.js.
func libGone(err error) (code, said string) {
	switch {
	case errors.Is(err, libshare.ErrGone):
		return "lib_gone", "This is no longer shared: its author stopped sharing it, or it was taken down"
	case errors.Is(err, libshare.ErrOff):
		return "share_off", "Sharing isn't available in this MegaPie"
	case errors.Is(err, libshare.ErrSecret):
		return "lib_secret", "The text holds what looks like a key or token: take it out before sharing"
	}
	return "", ""
}
