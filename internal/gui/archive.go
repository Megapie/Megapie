package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

type archiveStore interface {
	Open(ctx context.Context, name string) (io.ReadCloser, int64, error)
}

var localArchive = func() archiveStore { return gateway.LocalArchive() }

// archivePreviewBody is the most of a body the page is sent to show; a
// longer one is left out, for the file to be downloaded (#447). Its size
// is told here, so a large body never reaches the page.
const archivePreviewBody = 256 << 10

// archivePreview is an archived call as the page shows it: a body longer
// than archivePreviewBody left out (Omitted), or, for an archive over
// gateway.ArchiveReadMost, nothing but its size (Large).
type archivePreview struct {
	ID       string        `json:"id,omitempty"`
	Call     *gateway.Call `json:"call,omitempty"`
	Request  *previewPart  `json:"request,omitempty"`
	Response *previewPart  `json:"response,omitempty"`
	Bytes    int64         `json:"bytes"` // the archive file's, -1 when not known
	Large    bool          `json:"large,omitempty"`
}

type previewPart struct {
	gateway.ArchivePart
	Omitted bool `json:"omitted,omitempty"`
}

func preview(p gateway.ArchivePart) *previewPart {
	if p.Size == 0 {
		p.Size = int64(len(p.Body)) // archived before #447
	}
	out := &previewPart{ArchivePart: p}
	if len(p.Body) > archivePreviewBody {
		out.Body, out.Omitted = "", true
	}
	return out
}

func openArchive(r *http.Request) (io.ReadCloser, int64, string, error) {
	if gateway.HidesRequestText() {
		return nil, 0, "", gateway.ErrNotArchived
	}
	date, id := r.URL.Query().Get("date"), r.URL.Query().Get("id")
	name, ok := gateway.ArchiveName(date, id)
	if !ok {
		return nil, 0, "", fmt.Errorf("%s/%s is not a request archive's date and id", date, id)
	}
	if body, size, err := localArchive().Open(r.Context(), name); !errors.Is(err, gateway.ErrNotArchived) {
		if err != nil {
			return nil, 0, "", err
		}
		return body, size, date + "-" + id, nil
	}
	// one this run of magpie knows it has yet to save, or lost, says so,
	// not everything that could have been
	why := archiveMissing(date + "/" + id)
	if why != nil {
		return nil, 0, "", why
	}
	return nil, 0, "", errors.New("Not in the archive on this computer: it is saved just after the call, the oldest are removed past the archive's size, or the save failed (MegaPie's log says why)")
}

// archiveMissing is why the call "<date>/<id>" isn't in the archive, nil
// when this run of magpie doesn't know.
func archiveMissing(name string) error {
	switch waiting, dropped, failed := gateway.ArchiveMissing(name); {
	case waiting:
		return errors.New("Not saved yet: the calls before it are being saved. Try again in a moment.")
	case dropped:
		return errors.New("Not in the archive: too many calls were waiting to be saved at once.")
	case failed:
		return errors.New("Not in the archive: saving it failed (MegaPie's log says why).")
	}
	return nil
}

func forgetArchiveText() {
	if gw := served.Load(); gw != nil {
		gw.ForgetRequestText()
	}
	lastCall.Lock()
	lastCall.c = archivedCopy{}
	lastCall.Unlock()
}

func archiveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/settings/archive/clear", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Confirm bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.Confirm {
			http.Error(rw, "confirmation required", http.StatusBadRequest)
			return
		}
		err := gateway.ClearLocalArchive()
		forgetArchiveText()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, archiveState())
	})
	mux.HandleFunc("POST /api/settings/archive", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		s.RequestArchiveLocal = in.On
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		if !in.On {
			gateway.StopArchiveWrites()
			forgetArchiveText()
		}
		writeJSON(rw, archiveState())
	})
	mux.HandleFunc("GET /api/archive", func(rw http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		rw.Header().Set("Cache-Control", "no-store")
		body, size, name, err := openArchive(r.WithContext(ctx))
		if err != nil {
			fail(rw, err)
			return
		}
		defer body.Close()
		a, n, err := gateway.ReadArchive(body, size)
		if errors.Is(err, gateway.ErrArchiveTooLarge) {
			writeJSON(rw, archivePreview{Bytes: n, Large: true})
			return
		}
		if err != nil {
			fail(rw, fmt.Errorf("%s is not a request archive: %v", name, err))
			return
		}
		writeJSON(rw, archivePreview{ID: a.ID, Call: &a.Call, Request: preview(a.Request), Response: preview(a.Response), Bytes: n})
	})
	// the archive's file, whole and as saved, to the browser
	// that asks: magpie web's
	mux.HandleFunc("GET /api/archive/file", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Cache-Control", "no-store")
		body, size, name, err := openArchive(r)
		if err != nil {
			fail(rw, err)
			return
		}
		defer body.Close()
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("Content-Disposition", `attachment; filename="megapie-request-`+name+`.json"`)
		if size >= 0 {
			rw.Header().Set("Content-Length", fmt.Sprint(size))
		}
		io.Copy(rw, body)
	})
	// and, in the app, to Downloads
	mux.HandleFunc("POST /api/archive/export", func(rw http.ResponseWriter, r *http.Request) {
		body, _, name, err := openArchive(r)
		if err != nil {
			fail(rw, err)
			return
		}
		defer body.Close()
		path, err := saveDownload(downloads(), "megapie-request-"+name, ".json", body)
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]any{"path": appdir.Tilde(path)})
	})
}

// saveDownload writes what r reads to dir/<stem><ext>, or <stem>-2<ext>…
// when that is there: whole, or not at all. It is the user's alone to
// open: what is saved so is a chat, a request, the words to mask.
func saveDownload(dir, stem, ext string, r io.Reader) (string, error) {
	tmp, err := appdir.CreateTemp(dir, "."+stem+"-*.part")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	name := filepath.Join(dir, stem+ext)
	for i := 2; ; i++ { // never over an earlier one
		if _, err := os.Stat(name); err != nil {
			break
		}
		name = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
	}
	if err := os.Rename(tmp.Name(), name); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return name, nil
}

type archiveJSON struct {
	On     bool   `json:"on"`
	Folder string `json:"folder,omitempty"`
	Cap    int64  `json:"cap,omitempty"` // bytes
	Error  string `json:"error,omitempty"`
}

func archiveState() archiveJSON { return archiveFor(settings.Load()) }

func archiveFor(s settings.Settings) archiveJSON {
	var a archiveJSON
	a.On, a.Folder, a.Cap = s.RequestArchiveLocal, appdir.Tilde(gateway.LocalArchive().Dir), gateway.LocalArchiveCap
	if a.On {
		a.Error, _ = gateway.ArchiveError()
	}
	return a
}
