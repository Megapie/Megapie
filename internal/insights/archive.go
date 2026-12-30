package insights

import (
	"context"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/gateway"
)

type archiveMeta struct {
	Numbers map[string]float64 `json:"numbers,omitempty"`
	Kept    string             `json:"kept,omitempty"`
	Stream  *bool              `json:"stream,omitempty"`
	route   int64
}

func (s *Reader) describe(ctx context.Context, r *request, version uint64, detail bool, fields []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	date, id, _ := strings.Cut(r.archive, "/")
	if _, ok := gateway.ArchiveName(date, id); !ok {
		return nil
	}
	f, err := os.Stat(filepath.Join(gateway.LocalArchive().Dir, date, id+".json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !f.Mode().IsRegular() {
		return nil
	}
	if !detail {
		r.Kept = "archive"
		return nil
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	if s.metaVersion != version || !slices.Equal(fields, s.fields) || s.meta == nil {
		s.metaVersion = version
		s.fields = slices.Clone(fields)
		s.meta = map[string]archiveMeta{}
	}
	meta, ok := s.meta[r.archive]
	if !ok {
		a, state, err := r.openArchive(ctx)
		if state != "" || err != nil {
			return err
		}
		meta = measure(a, fields)
		if len(s.meta) >= 2048 {
			clear(s.meta)
		}
		s.meta[r.archive] = meta
	}
	if meta.route == 0 || r.ID == 0 || meta.route == r.ID {
		if meta.Stream == nil {
			meta.Stream = r.Stream
		}
		r.archiveMeta = meta
	}
	return nil
}

func measure(a gateway.Archived, fields []string) archiveMeta {
	m := archiveMeta{Kept: "archive", route: a.Call.Route}
	streamed := gjson.Get(a.Request.Body, "stream")
	if streamed.Type == gjson.True || streamed.Type == gjson.False {
		b := streamed.Bool()
		m.Stream = &b
	}
	body := strings.TrimSpace(a.Response.Body)
	if strings.Contains(http.Header(a.Response.Headers).Get("Content-Type"), "text/event-stream") || strings.HasPrefix(body, "data:") {
		yes := true
		m.Stream = &yes
	}
	if len(fields) == 0 {
		return m
	}
	parse := func(text string) bool {
		for _, key := range fields {
			if v := gjson.Get(text, key); v.Type == gjson.Number && !math.IsNaN(v.Num) && !math.IsInf(v.Num, 0) {
				if m.Numbers == nil {
					m.Numbers = make(map[string]float64)
				}
				m.Numbers[key] = v.Num
			}
		}
		return len(m.Numbers) > 0
	}
	if strings.HasPrefix(body, "{") {
		parse(body)
	} else {
		for len(body) > 0 {
			i := strings.LastIndexByte(body, '\n')
			line := body[i+1:]
			if data, ok := strings.CutPrefix(line, "data:"); ok && parse(data) {
				break
			}
			if i < 0 {
				break
			}
			body = body[:i]
		}
	}
	return m
}

func titleOf(a gateway.Archived) string {
	a.Response.Body = ""
	for _, p := range a.Conversation().Input {
		if p.Role != "user" || p.Kind != "text" {
			continue
		}
		text := strings.Join(strings.Fields(p.Text), " ")
		if text == "" {
			continue
		}
		chars := []rune(text)
		if len(chars) > 64 {
			return string(chars[:64]) + "…"
		}
		return text
	}
	return ""
}
