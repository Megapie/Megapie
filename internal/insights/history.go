package insights

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

type request struct {
	Window int   `json:"window,omitempty"`
	Sent   int64 `json:"sent,omitempty"`
	archiveMeta
	Requested string `json:"req,omitempty"`
	Served    string `json:"served,omitempty"`
	Stop      string `json:"stop,omitempty"`
	Reasoning int    `json:"reasoning,omitempty"`
	Effort    string `json:"effort,omitempty"`
	sub       string
	archive   string
	tried     bool     // a try that handed its request on (usage.Record.HandedOn): billed, and no request of its own
	Step      string   `json:"step,omitempty"`
	Redo      int      `json:"redo,omitempty"`
	Waste     string   `json:"waste,omitempty"`
	ID        int64    `json:"id,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Path      string   `json:"path,omitempty"`
	Up        int      `json:"up,omitempty"`
	Down      int      `json:"down,omitempty"`
	Rejected  bool     `json:"rejected,omitempty"`
	DecodeMS  int64    `json:"decodeMS,omitempty"`
	At        int64    `json:"at"`
	MS        int64    `json:"ms"`
	TTFT      int64    `json:"ttft,omitempty"`
	Queued    int64    `json:"queued,omitempty"`
	Speed     float64  `json:"speed,omitempty"`
	Waiting   bool     `json:"waiting,omitempty"`
	Member    string   `json:"member,omitempty"`
	Agent     string   `json:"agent,omitempty"`
	Model     string   `json:"model"`
	Provider  string   `json:"provider"`
	Node      string   `json:"node,omitempty"`
	Input     int      `json:"input"`
	Read      int      `json:"read"`
	Output    int      `json:"output"`
	Key       string   `json:"key,omitempty"`
	Session   string   `json:"session,omitempty"`
	Status    int      `json:"status"`
	Failed    bool     `json:"failed,omitempty"`
	Canceled  bool     `json:"canceled,omitempty"`
	Cost      *float64 `json:"cost"`
}

type totals struct {
	Redo    int     `json:"redo,omitempty"`
	RedoTok int     `json:"redoTok,omitempty"`
	Calls   int     `json:"calls"`
	Failed  int     `json:"failed"`
	Input   int     `json:"input"`
	Output  int     `json:"output"`
	Read    int     `json:"read"`
	Cost    float64 `json:"cost"`
	Unknown int     `json:"unknown"`
}

func (t *totals) add(x request) {
	if !x.tried {
		t.Calls++
	}
	if x.Waste == "redo" || x.Waste == "part" {
		t.Redo++
		t.RedoTok += x.Redo
	}
	if x.Failed {
		t.Failed++
	}
	t.Input += x.Input
	t.Output += x.Output
	t.Read += x.Read
	if x.Cost == nil {
		t.Unknown++
	} else {
		t.Cost += *x.Cost
	}
}

type member struct {
	Removed bool               `json:"removed,omitempty"`
	Last    int64              `json:"last,omitempty"`
	Days    [14]float64        `json:"days"`
	Models  map[string]*totals `json:"models,omitempty"`
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Off     bool               `json:"off"`
	Limits  []budget.Status    `json:"limits,omitempty"`
	totals
}

type session struct {
	firstRow int
	Title    string   `json:"title,omitempty"`
	First    int64    `json:"first"`
	From     int      `json:"from"`
	To       int      `json:"to"`
	Bars     [][2]int `json:"bars"`
	ID       string   `json:"id"`
	Member   string   `json:"member"`
	Agent    string   `json:"agent"`
	At       int64    `json:"at"`
	Models   []string `json:"models"`
	totals
}

type ledger struct {
	rows []request
	next time.Time
}

func summarize(r usage.Record, cost func(usage.Record) (float64, bool)) request {
	x := request{At: r.Time.UnixMilli(), MS: r.Millis, TTFT: r.TTFT, Queued: r.Queued, Key: r.CallerKeyID, Member: r.CallerKeyName, Agent: r.Agent, Provider: r.Provider, Model: cmp.Or(r.Model, r.Requested), Input: r.Input + r.CacheWrite, Read: r.CacheRead, Output: r.Output, Status: r.Status, Failed: r.LostRequest(), Canceled: r.Canceled()}
	if x.tried = r.HandedOn; !x.tried {
		x.archive = r.Archive
	}
	x.Sent = r.Sent
	x.Requested, x.Served, x.Stop, x.Reasoning, x.Effort = r.Requested, r.Served, r.Stop, r.Reasoning, r.Effort
	x.ID, x.Kind, x.Rejected, x.sub = r.RouteID, r.Kind, r.Rejected, r.Subagent
	x.Up, x.Down = r.UpBytes, r.DownBytes
	if path, _, _ := strings.Cut(r.Endpoint, "?"); strings.HasPrefix(path, "/") {
		x.Path = path
	}
	if name := cmp.Or(r.Session, r.NativeSession); name != "" {
		h := sha256.Sum256([]byte(x.Key + "\x00" + x.Agent + "\x00" + name))
		x.Session = hex.EncodeToString(h[:12])
	}
	if n, d := r.Decode(); d > 0 && r.Answered() {
		x.DecodeMS = d
		x.Speed = float64(n) * 1000 / float64(d)
	}
	if c, known := cost(r); known {
		x.Cost = &c
	}
	return x
}

func (s *Reader) records(ctx context.Context, now time.Time) ([]request, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.history != nil && now.Before(s.history.next) {
		return s.history.rows, nil
	}
	defer provider.Hold()()
	cost := usage.NewCoster()
	extra := usage.ExtraLookup()
	l := &ledger{next: now.Add(5 * time.Second)}
	since := now.AddDate(0, 0, -31)
	if f := usage.VisitWhole(since, func(r usage.Record) {
		if ctx.Err() != nil || r.IsReported() || r.Computer != "" || r.TriedOnly() {
			return
		}
		x := summarize(r, cost)
		if mode := extra(usage.Row{Record: r}).RequestType; mode != "" {
			stream := mode == usage.RequestStream
			x.Stream = &stream
		}
		x.Node = r.Host
		l.rows = append(l.rows, x)
	}); f != nil {
		return nil, f
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(l.rows, func(a, b request) int { return cmp.Compare(b.At, a.At) })
	markRedo(l.rows)
	s.history = l
	return l.rows, nil
}

type report struct {
	ArchiveVersion uint64            `json:"archiveVersion,omitempty"`
	ShareTotal     float64           `json:"shareTotal"`
	Points         []point           `json:"points,omitempty"`
	Bucket         string            `json:"bucket,omitempty"`
	Zone           string            `json:"zone,omitempty"`
	Bad            int               `json:"bad"`
	Stat           *stats            `json:"stat,omitempty"`
	Names          map[string]string `json:"names,omitempty"`
	Rows           []request         `json:"rows"`
	Members        []*member         `json:"members,omitempty"`
	Sessions       []*session        `json:"sessions,omitempty"`
	HasMembers     bool              `json:"hasMembers"`
	HasSessions    bool              `json:"hasSessions"`
	Count          int               `json:"count"`
	totals
}

func (s *Reader) historyView(ctx context.Context, nodes []instance, q url.Values) (report, error) {
	now := time.Now()
	rows, err := s.records(ctx, now)
	if err != nil {
		return report{}, err
	}
	var people []*member
	keys, err := access.List()
	if err != nil {
		return report{}, err
	}
	if q.Get("view") == "members" {
		limits := budget.AllOf(keys, now)
		for i, k := range keys {
			people = append(people, &member{ID: k.ID, Name: cmp.Or(k.Name, k.ID), Off: k.Off, Limits: limits[i]})
		}
	}
	var version uint64
	if q.Has("archive") {
		version = gateway.ArchiveVersion()
	}
	onlyKept := q.Get("view") == "requests" && q.Get("kept") == "1"
	sortMeta := q.Get("view") == "requests" && q.Get("sort") == "stream"
	if onlyKept || sortMeta {
		filtered := make([]request, 0)
		since := startOfPeriod(q.Get("period"), now).UnixMilli()
		for _, r := range rows {
			if r.At < since || q.Get("key") != "" && q.Get("key") != r.Key || len(q["model"]) > 0 && !slices.Contains(q["model"], r.Model) {
				continue
			}
			n := slices.IndexFunc(nodes, func(n instance) bool { return n.owns(r.Provider, r.Node) })
			if n < 0 {
				continue
			}
			r.Node = nodes[n].ID
			if version != 0 && r.archive != "" {
				if err := s.describe(ctx, &r, version, sortMeta, q["metric"]); err != nil {
					return report{}, err
				}
			}
			if !onlyKept || r.Kept != "" {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	result := aggregate(rows, nodes, people, q, now)
	if q.Get("view") == "requests" || q.Get("session") != "" {
		result.ArchiveVersion = version
		if result.ArchiveVersion != 0 {
			for i := range result.Rows {
				r := &result.Rows[i]
				r.Step = r.stepID()
				if r.Step != "" && !sortMeta {
					if err := s.describe(ctx, r, version, true, q["metric"]); err != nil {
						return report{}, err
					}
				}
			}
		}
	}
	if q.Get("view") == "sessions" && version != 0 {
		result.ArchiveVersion = version
		for _, item := range result.Sessions {
			if item.firstRow == 0 {
				continue
			}
			a, state, err := rows[item.firstRow-1].openArchive(ctx)
			if err != nil {
				return report{}, err
			}
			if state == "" {
				item.Title = titleOf(a)
			}
		}
	}
	if version != 0 && gateway.ArchiveVersion() != version {
		return report{Rows: []request{}}, nil
	}
	result.HasMembers = len(keys) > 0 || len(result.Members) > 0
	result.Names = map[string]string{}
	for _, k := range keys {
		result.Names[k.ID] = cmp.Or(k.Name, k.ID)
	}
	for _, m := range result.Members {
		result.Names[m.ID] = m.Name
	}
	return result, nil
}

func startOfPeriod(period string, now time.Time) time.Time {
	since := now.Add(-24 * time.Hour)
	switch period {
	case "today":
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	case "3d":
		since = now.AddDate(0, 0, -3)
	case "7d":
		since = now.AddDate(0, 0, -7)
	case "30d":
		since = now.AddDate(0, 0, -30)
	case "month":
		since = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	}
	return since
}

func aggregate(rows []request, nodes []instance, people []*member, q url.Values, now time.Time) report {
	out := report{Rows: []request{}, Members: people}
	members := map[string]*member{}
	for _, m := range people {
		members[m.ID] = m
	}
	sessions := map[string]*session{}
	since := startOfPeriod(q.Get("period"), now)
	skip, _ := strconv.Atoi(q.Get("offset"))
	skip = max(0, skip)
	size, _ := strconv.Atoi(q.Get("size"))
	if size != 25 && size != 100 && size != 200 {
		size = 50
	}
	models, key, sess := q["model"], q.Get("key"), q.Get("session")
	redoOnly, errorsOnly := q.Get("redo") == "1", q.Get("errors") == "1"
	memberView := q.Get("view") == "members"
	sessionView := q.Get("view") == "sessions" && sess == ""
	var timeline map[string]int
	if memberView {
		timeline = out.timeline(since, now, q.Get("period") == "today")
	}
	var matched []int
	var stat samples
	day0 := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := map[string]int{}
	for i := 0; i < 14; i++ {
		days[day0.AddDate(0, 0, i-13).Format(time.DateOnly)] = i
	}
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	index := map[string]*instance{}
	for i := range nodes {
		for _, p := range nodes[i].Providers {
			index[p] = &nodes[i]
		}
	}
	for ix, x := range rows {
		n := index[x.Provider]
		if n == nil || !n.owns(x.Provider, x.Node) {
			continue
		}
		x.Node = n.ID
		if x.Session != "" {
			out.HasSessions = true
		}
		if len(models) > 0 && !slices.Contains(models, x.Model) {
			continue
		}
		var at time.Time
		if memberView {
			at = time.UnixMilli(x.At).In(now.Location())
			if x.Key != "" && members[x.Key] == nil && (key == "" || key == x.Key) {
				m := &member{ID: x.Key, Name: cmp.Or(x.Member, x.Key), Removed: true}
				members[x.Key] = m
				out.Members = append(out.Members, m)
			}
			if m := members[x.Key]; m != nil {
				m.Last = max(m.Last, x.At)
				if i, ok := days[at.Format(time.DateOnly)]; ok && x.Cost != nil {
					m.Days[i] += *x.Cost
				}
			}
		}
		if x.At < since.UnixMilli() {
			continue
		}
		if f := q.Get("node"); f != "" && f != x.Node {
			continue
		}
		if memberView && x.Cost != nil {
			out.ShareTotal += *x.Cost
		}
		if key != "" && x.Key != key {
			continue
		}
		if sess != "" && x.Session != sess {
			continue
		}
		if m := members[x.Key]; m != nil {
			x.Member = m.Name
		}
		if search != "" && !strings.Contains(strings.ToLower(strings.Join([]string{x.Provider, x.Model, x.Agent, x.Member, x.Session, strconv.FormatInt(x.ID, 10)}, " ")), search) {
			continue
		}
		if x.Failed {
			out.Bad++
		}
		if (errorsOnly && !x.Failed) || (redoOnly && x.Waste != "redo" && x.Waste != "part") {
			continue
		}
		out.add(x)
		if m := members[x.Key]; m != nil {
			m.add(x)
		}
		if memberView {
			out.addPoint(timeline, at, x, members[key])
			continue
		}
		if sessionView {
			if x.Session == "" {
				continue
			}
			item := sessions[x.Session]
			if item == nil {
				item = &session{ID: x.Session, At: x.At, Agent: x.Agent, Member: x.Member, Bars: [][2]int{}}
				sessions[x.Session] = item
				if out.Count >= skip && len(out.Sessions) < size {
					out.Sessions = append(out.Sessions, item)
				}
				out.Count++
			}
			if x.archive != "" {
				item.firstRow = ix + 1
			}
			item.First = x.At
			if !x.tried {
				if item.Calls == 0 {
					item.To = x.Input + x.Read
				}
				item.From = x.Input + x.Read
				if len(item.Bars) < 64 {
					item.Bars = append(item.Bars, [2]int{x.Read, x.Input})
				}
			}
			item.add(x)
			if !slices.Contains(item.Models, x.Model) {
				item.Models = append(item.Models, x.Model)
			}
		} else if !x.tried {
			matched = append(matched, ix)
			stat.add(x)
		}
	}
	if sessionView {
		for _, item := range out.Sessions {
			slices.Reverse(item.Bars)
		}
		return out
	}
	if memberView {
		return out
	}
	out.Count = len(matched)
	out.Stat = stat.summary(out.totals)
	asc := q.Get("dir") == "asc"
	if order := q.Get("sort"); order != "" && (order != "at" || asc) {
		slices.SortStableFunc(matched, func(a, b int) int {
			c := compare(&rows[a], &rows[b], order)
			if asc {
				return c
			}
			return -c
		})
	}
	start := min(skip, len(matched))
	for _, ix := range matched[start:min(start+size, len(matched))] {
		x := rows[ix]
		n := index[x.Provider]
		x.Node = n.ID
		if sess != "" {
			p := provider.Provider{Contexts: n.contexts[x.Provider]}
			x.Window = p.ContextOf(x.Model)
		}
		out.Rows = append(out.Rows, x)
	}
	return out
}
