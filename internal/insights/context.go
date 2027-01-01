package insights

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/redact"
	"github.com/yetone/magpie/internal/sessions"
)

type contextView struct {
	Raw    *rawView        `json:"raw,omitempty"`
	State  string          `json:"state,omitempty"`
	Input  []sessions.Part `json:"input,omitempty"`
	Output []sessions.Part `json:"output,omitempty"`
	Cut    bool            `json:"cut,omitempty"`
}

func (r request) stepID() string {
	if r.archive == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(r.archive))
	return hex.EncodeToString(sum[:12])
}

func (s *Reader) requestContext(ctx context.Context, nodes []instance, q url.Values) (contextView, error) {
	version := gateway.ArchiveVersion()
	if version == 0 {
		return contextView{State: "off"}, nil
	}
	missing := contextView{State: "missing"}
	session, step := q.Get("session"), q.Get("step")
	if step == "" {
		return missing, nil
	}
	rows, err := s.records(ctx, time.Now())
	if err != nil {
		return contextView{}, err
	}
	for _, r := range rows {
		if r.Session != session || r.stepID() != step {
			continue
		}
		if !slices.ContainsFunc(nodes, func(n instance) bool { return n.owns(r.Provider, r.Node) }) {
			continue
		}
		a, state, err := r.openArchive(ctx)
		if err != nil || state != "" {
			return contextView{State: state}, err
		}
		var result contextView
		if q.Get("mode") == "raw" {
			result.Raw = rawOf(a)
		} else {
			result = turn(a, q.Get("mode") == "turn")
		}
		if current := gateway.ArchiveVersion(); current != version {
			if current == 0 {
				return contextView{State: "off"}, nil
			}
			return missing, nil
		}
		return result, ctx.Err()
	}
	return missing, nil
}

func (r request) openArchive(ctx context.Context) (gateway.Archived, string, error) {
	var empty gateway.Archived
	if err := ctx.Err(); err != nil {
		return empty, "", err
	}
	date, id, _ := strings.Cut(r.archive, "/")
	name, ok := gateway.ArchiveName(date, id)
	if !ok {
		return empty, "missing", nil
	}
	f, size, err := gateway.LocalArchive().Open(ctx, name)
	if errors.Is(err, gateway.ErrNotArchived) {
		if waiting, _, _ := gateway.ArchiveMissing(r.archive); waiting {
			return empty, "saving", nil
		}
		return empty, "missing", nil
	}
	if err != nil {
		return empty, "", err
	}
	defer f.Close()
	a, _, err := gateway.ReadArchive(f, size)
	if err != nil {
		return empty, "unreadable", nil
	}
	if a.ID != r.archive || a.Call.Route != 0 && r.ID != 0 && a.Call.Route != r.ID {
		return empty, "missing", nil
	}
	return a, "", ctx.Err()
}

type rawView struct {
	Path            string      `json:"path"`
	Status          int         `json:"status"`
	Request         string      `json:"request"`
	Response        string      `json:"response"`
	RequestHeaders  [][2]string `json:"requestHeaders"`
	ResponseHeaders [][2]string `json:"responseHeaders"`
	Cut             bool        `json:"cut"`
}

func rawOf(a gateway.Archived) *rawView {
	headers := func(h map[string][]string) [][2]string {
		out := [][2]string{}
		for k, vs := range h {
			name := http.CanonicalHeaderKey(k)
			switch name {
			case "Accept", "Content-Type", "Content-Length", "Content-Encoding", "Transfer-Encoding", "Cache-Control", "Date", "Server", "User-Agent", "X-Request-Id", "Retry-After", "Server-Timing":
				for _, v := range vs {
					out = append(out, [2]string{name, redact.ScrubHeader(name, v)})
				}
			}
		}
		slices.SortStableFunc(out, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
		return out
	}
	path, _, _ := strings.Cut(a.Request.Path, "?")
	return &rawView{Path: redact.Scrub(path), Status: a.Response.Status,
		Request: string(redact.ScrubJSON([]byte(a.Request.Body))), Response: string(redact.ScrubJSON([]byte(a.Response.Body))),
		RequestHeaders: headers(a.Request.Headers), ResponseHeaders: headers(a.Response.Headers), Cut: a.Request.Truncated || a.Response.Truncated}
}

func turn(a gateway.Archived, onlyNew bool) contextView {
	t := a.Conversation()
	if onlyNew {
		for i := len(t.Input) - 1; i >= 0; i-- {
			p := t.Input[i]
			if p.Role == "assistant" || p.Role == "system" {
				t.Input = t.Input[i+1:]
				break
			}
		}
	}
	return contextView{Input: t.Input, Output: t.Output, Cut: t.Cut}
}

type searchQuery struct {
	Session string `json:"session"`
	Query   string `json:"query"`
}

type matches struct {
	Steps []string `json:"steps"`
}

func (s *Reader) find(ctx context.Context, nodes []instance, q searchQuery) (matches, error) {
	version := gateway.ArchiveVersion()
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	if version == 0 || q.Session == "" || needle == "" {
		return matches{}, nil
	}
	now := time.Now()
	rows, err := s.records(ctx, now)
	if err != nil {
		return matches{}, err
	}
	since := now.AddDate(0, 0, -30).UnixMilli()
	hit := func(p sessions.Part) bool {
		return strings.Contains(strings.ToLower(p.Name), needle) || strings.Contains(strings.ToLower(p.Text), needle)
	}
	var out matches
	first := true
	for _, r := range slices.Backward(rows) {
		if r.tried || r.Session != q.Session || r.At < since || !slices.ContainsFunc(nodes, func(n instance) bool { return n.owns(r.Provider, r.Node) }) {
			continue
		}
		if gateway.ArchiveVersion() != version {
			return matches{}, nil
		}
		a, state, err := r.openArchive(ctx)
		if err != nil {
			return matches{}, err
		}
		if state == "" {
			d := turn(a, !first)
			if slices.ContainsFunc(d.Input, hit) || slices.ContainsFunc(d.Output, hit) {
				out.Steps = append(out.Steps, r.stepID())
			}
		}
		first = false
	}
	if gateway.ArchiveVersion() != version {
		return matches{}, nil
	}
	return out, ctx.Err()
}
