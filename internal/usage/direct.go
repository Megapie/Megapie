package usage

import (
	"cmp"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
)

// DirectByAgent counts only this computer's direct calls. When requested,
// visit receives prompt sizes newest first, after the same gateway pairing
// and fork deduplication as Direct. Session keys stay within this pass.
func DirectByAgent(p Period, now time.Time, visit func(agent, session, model string, input int)) []Share {
	groups := map[string]*Share{}
	f := Filter{Through: SourceSession, Computer: ThisComputer}
	directRowsEach(p, now, func(rows []Row) {
		for i := range rows {
			r := &rows[i]
			if !f.keepsRow(r) {
				continue
			}
			id := AgentOf(r.Agent)
			g := groups[id]
			if g == nil {
				g = &Share{ID: id}
				groups[id] = g
			}
			g.addRow(*r)
			if visit == nil || !r.Answered() {
				continue
			}
			key := r.Session
			if r.codexActor != "" {
				key = r.codexActor
			} else if r.Subagent != "" && key != "" {
				key += "\x00" + r.Subagent
			}
			if input := r.Input + r.CacheRead + r.CacheWrite; input > 0 {
				visit(id, key, cmp.Or(r.Served, r.Model), input)
			}
		}
	})
	return sharesOf(groups)
}

// Direct is a period's calls the agents made on their own, which the gateway
// never saw: those their session files record (Codex, Claude Code, Claude
// Desktop…), summed up as Summarize sums the gateway's, by agent, model and
// account. The Usage page's Requests tab and the tray panel count them
// beside the gateway's; magpie usage and the TUI show them in a part of
// their own (Kumo31 on Discord: Codex used outside magpie was on the
// window's Usage tab but not in magpie usage).
func Direct(p Period) Summary {
	now := localNow()
	return directEach(p, now, func(yield func([]Row)) { directRowsEach(p, now, yield) })
}

// Summaries is Summarize(p) and Direct(p) asked at one moment, for a page
// that shows the two together: asked one after the other, midnight could
// fall between them and set one day's calls through magpie beside the next
// day's calls not through it. The gateway's sessions are its top
// summaryCacheSessions (SummarizeTop), of its SessionCount: a page lists a
// few, and the summary of a long history is then kept rather than worked
// out again.
func Summaries(p Period) (Summary, Summary) {
	now := localNow()
	return topSummary(p, now, summaryCacheSessions), directEach(p, now, func(yield func([]Row)) { directRowsEach(p, now, yield) })
}

// SummariesWhere is Summaries of the calls f keeps, the gateway's and the
// agents' own alike (#10921): magpie usage --agent, --key, --model.
func SummariesWhere(p Period, f Filter) (Summary, Summary) {
	if f == (Filter{}) {
		return Summaries(p)
	}
	now := localNow()
	return whereSummary(p, now, f), directEach(p, now, func(yield func([]Row)) {
		directRowsEach(p, now, func(rows []Row) {
			kept := rows[:0]
			for _, r := range rows {
				if f.keepsRecord(&r.Record, r.thread()) {
					kept = append(kept, r)
				}
			}
			yield(kept)
		})
	})
}

// ownCallsIn is ownCalls of a slice the caller owns, as sessions.Calls
// hands back: the calls through the gateway are dropped where they lie.
// A copy of the rest was another slice the size of the period's calls,
// live beside cs while it was made: ~435MB on an All page's first read
// on a test Mac's history.
func ownCallsIn(cs []sessions.Call) []sessions.Call {
	n := 0
	for i := range cs {
		if !viaGateway(cs[i]) {
			if n != i {
				cs[n] = cs[i]
			}
			n++
		}
	}
	clear(cs[n:]) // the strings of the calls dropped
	return cs[:n]
}

// SummarizeAllTopIn is SummarizeTopIn with this computer's own agent session
// calls (not through magpie, as Direct counts them) merged into the same
// totals, timeline, agents, models, accounts and sessions, so the Usage
// Overview can match the Requests tab's scope (ming_li52905 on X).
func SummarizeAllTopIn(p Period, n int, zone *time.Location) Summary {
	if zone == nil {
		zone = Zone("")
	}
	now := Clock().In(zone)
	gw := topSummary(p, now, n)
	return mergeDirectEach(gw, p, now, func(yield func([]Row)) { directRowsEach(p, now, yield) }, n)
}

// directRowsEach pairs the local calls against gateway blocks without
// materializing the gateway's rows. The consumer keeps none of each batch.
func directRowsEach(p Period, now time.Time, yield func([]Row)) {
	readCleared()
	since, until := p.Since(now), p.Until(now)
	var logs []sessions.Call
	if LogCalls != nil { // a test's calls, which it may keep
		logs = ownCalls(LogCalls(since))
	} else {
		logs = ownCallsIn(sessions.Calls(since))
	}
	calls := ledgerCalls{local: logs, others: sharedRecords(since)}
	if len(logs) > 0 {
		var gateways []*rowChunk
		for _, b := range readLogSnapshot().blocks {
			if !since.IsZero() && b.Latest.Before(since.Add(-24*time.Hour)) {
				continue
			}
			if c := b.unpack(); c != nil {
				gateways = append(gateways, c)
			}
		}
		calls.match(gateways, since)
	}
	calls.chunks(since, until, yield)
}

var directChunk = 1 << 16

// A single batch buffer holds only rows that survived matching, including
// those from other computers. The input indexes never change between batches.
func (l ledgerCalls) chunks(since, until time.Time, yield func([]Row)) {
	size := l.size()
	if size == 0 {
		return
	}
	rows := make([]Row, 0, min(directChunk, size))
	flush := func() {
		newestFirst(rows)
		yield(rows)
		rows = rows[:0]
	}
	l.each(since, until, func(row Row) {
		if !(Filter{}).keepsRow(&row) {
			return
		}
		rows = append(rows, row)
		if len(rows) == cap(rows) {
			flush()
		}
	})
	if len(rows) != 0 {
		flush()
	}
}

func direct(p Period, now time.Time, rows []Row) Summary {
	return directEach(p, now, func(yield func([]Row)) { yield(rows) })
}

// directEach is direct of the rows each hands its yield.
func directEach(p Period, now time.Time, each func(yield func([]Row))) Summary {
	s := Summary{Period: p.shown(), Since: p.Since(now), Bucket: "day", Agents: []Group{}, Models: []Group{}, ProviderKeys: []Group{}, Accounts: []Group{}, CallerKeys: []Group{}, Sessions: []Group{}, Series: []Point{}}
	s.addDirect(p, now, each, nil, true)
	return s
}

func mergeDirect(gw Summary, p Period, now time.Time, rows []Row, n int) Summary {
	return mergeDirectEach(gw, p, now, func(yield func([]Row)) { yield(rows) }, n)
}

// mergeDirectEach is mergeDirect of the rows each hands its yield, read
// once as they come: none is kept.
func mergeDirectEach(gw Summary, p Period, now time.Time, each func(yield func([]Row)), n int) Summary {
	var firstDirect time.Time
	s := cloneSummary(gw)
	// All's timeline starts at its first call, the agents' own included,
	// known only once every row is read: its rows are summed by calendar
	// day, which every one of its buckets (a day, a week from a Monday) is
	// made of, and the days put in the buckets at the end
	all := p.shown() == All
	var days map[int32]*Totals
	if all {
		days = map[int32]*Totals{}
	}
	loc := now.Location()

	point := func(at time.Time) *Totals {
		t := at.In(loc)
		if all {
			if firstDirect.IsZero() || at.Before(firstDirect) {
				firstDirect = at
			}
			day := int32(t.Year())<<9 | int32(t.Month())<<5 | int32(t.Day())
			if days[day] == nil {
				days[day] = &Totals{}
			}
			return days[day]
		}
		if i := bucketIndex(s.Bucket, s.Since, t); i >= 0 && i < len(s.Series) {
			return &s.Series[i].Totals
		}
		return nil
	}
	if !s.addDirect(p, now, each, point, n != 0) {
		return gw
	}
	if all {
		if !firstDirect.IsZero() && (gw.Calls == 0 || firstDirect.In(loc).Before(gw.Since)) {
			since, bucket, pts := timeline(All, now, firstDirect)
			for _, pt := range s.Series {
				if pt.Calls == 0 {
					continue
				}
				if i := bucketIndex(bucket, since, pt.Time.In(loc)); i >= 0 && i < len(pts) {
					pts[i].Totals.Plus(pt.Totals)
				}
			}
			s.Since, s.Bucket, s.Series = since, bucket, pts
		}
		for d, t := range days {
			day := time.Date(int(d>>9), time.Month(d>>5&15), int(d&31), 0, 0, 0, 0, loc)
			if i := bucketIndex(s.Bucket, s.Since, day); i >= 0 && i < len(s.Series) {
				s.Series[i].Totals.Plus(*t)
			}
		}
	}

	return topOf(s, n)
}

func (s *Summary) addDirect(p Period, now time.Time, each func(yield func([]Row)), point func(time.Time) *Totals, withSessions bool) bool {
	from, until := p.Since(now), p.Until(now)
	some := false
	byID := func(groups []Group) map[string]*Group {
		m := make(map[string]*Group, len(groups))
		for i := range groups {
			m[groups[i].ID] = &groups[i]
		}
		return m
	}
	agents, models, accounts := byID(s.Agents), byID(s.Models), byID(s.Accounts)
	sessions := make(map[string]*Group, len(s.Sessions))
	for i := range s.Sessions {
		g := &s.Sessions[i]
		sessions[g.Agent+"|"+g.ID] = g
	}
	// a row is counted once (addRow), and its sum added to each group it is
	// in, their Rates counted in place: each group's addRow made the group
	// a new Rates for every row, its histograms copied (~0.8GB on an All
	// page's first read on a test Mac's history)
	own := ownRates{}
	// a Group is made only for a key not seen yet: taking g's address made
	// one on the heap for every row and every list
	put := func(m map[string]*Group, k string, g Group, d *Totals) *Group {
		p := m[k]
		if p == nil {
			p = new(Group)
			*p = g
			m[k] = p
		}
		own.plus(&p.Totals, d)
		return p
	}

	alias := provider.UsageAlias()
	extraSessions := 0
	// the account and session keys are built in kb and looked up as they are
	// (m[string(kb)] makes no string); one is kept only for a new key
	var kb []byte
	putKey := func(m map[string]*Group, a string, sep byte, b string, d *Totals, g Group) bool {
		kb = append(append(append(kb[:0], a...), sep), b...)
		p := m[string(kb)]
		added := p == nil
		if added {
			k := string(kb)
			if g.ID == "" {
				g.ID = k
			}
			p = new(Group)
			*p = g
			m[k] = p
		}
		own.plus(&p.Totals, d)
		return added
	}
	each(func(rows []Row) {
		for k := range rows {
			r := &rows[k]
			if r.Source != "log" || r.IsRejected() || r.Time.Before(from) || after(until, r.Time) {
				continue
			}
			some = true
			var d Totals
			d.addRow(*r)
			own.plus(&s.Totals, &d)
			if point != nil {
				if bucket := point(r.Time); bucket != nil {
					own.plus(bucket, &d)
				}
			}
			id := AgentOf(r.Agent)
			a := put(agents, id, Group{ID: id}, &d)
			if r.Time.After(a.Last) {
				a.Last = r.Time
			}
			key, model := pickedKey(r.Provider, r.Model, r.Served, alias)
			put(models, key, Group{ID: key, Provider: r.Provider, Model: model}, &d)
			if who := r.Account(); who != "" {
				putKey(accounts, r.Provider, '@', who, &d, Group{Provider: r.Provider, Account: who})
			}
			if root := r.thread().root; root != "" {
				if putKey(sessions, id, '|', root, &d, Group{ID: root, Agent: id}) {
					extraSessions++
				}
			}
		}
	})
	if !some {
		return false
	}
	own.done()
	s.Agents = groupSet{own: agents}.byTokens()
	s.Models = groupSet{own: models}.byTokens()
	s.Accounts = groupSet{own: accounts}.byTokens()
	if withSessions {
		s.Sessions = groupSet{own: sessions}.byTokens()
	}
	s.SessionCount += extraSessions
	return true
}
