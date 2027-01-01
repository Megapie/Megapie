package insights

import (
	"cmp"
	"slices"
	"time"
)

type point struct {
	At string                `json:"at"`
	By map[string][3]float64 `json:"by"`
}

func (r *report) timeline(since, now time.Time, hourly bool) map[string]int {
	r.Zone = now.Format("-07:00")
	r.Bucket = "day"
	step := func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }
	if hourly {
		r.Bucket = "hour"
		step = func(t time.Time) time.Time { return t.Add(time.Hour) }
	}
	at := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, now.Location())
	index := map[string]int{}
	for ; !at.After(now); at = step(at) {
		index[r.bucket(at)] = len(r.Points)
		r.Points = append(r.Points, point{At: at.Format(time.RFC3339), By: map[string][3]float64{}})
	}
	return index
}

func (r *report) bucket(t time.Time) string {
	if r.Bucket == "hour" {
		return t.Format("2006-01-02T15-07:00")
	}
	return t.Format(time.DateOnly)
}

func (r *report) addPoint(index map[string]int, at time.Time, x request, m *member) {
	id := x.Key
	if m != nil {
		id = x.Model
		if m.Models == nil {
			m.Models = map[string]*totals{}
		}
		if m.Models[id] == nil {
			m.Models[id] = &totals{}
		}
		m.Models[id].add(x)
	}
	i, ok := index[r.bucket(at)]
	if !ok {
		return
	}
	p := r.Points[i].By
	sample := p[id]
	if x.Cost != nil {
		sample[0] += *x.Cost
	}
	sample[1] += float64(x.Input + x.Read + x.Output)
	if !x.tried {
		sample[2]++
	}
	p[id] = sample
}

type samples struct {
	first, elapsed []int64
	tokens         int
	duration       int64
}
type stats struct {
	First   [2]int64 `json:"ttft"`
	Elapsed [2]int64 `json:"ms"`
	Hit     float64  `json:"hit"`
	Speed   float64  `json:"gen"`
}

func (s *samples) add(x request) {
	if x.Failed || x.Canceled {
		return
	}
	if x.TTFT > 0 {
		s.first = append(s.first, x.TTFT)
	}
	if x.MS > 0 {
		s.elapsed = append(s.elapsed, x.MS)
	}
	if x.DecodeMS > 0 {
		s.duration += x.DecodeMS
		s.tokens += x.Output
	}
}
func percentiles(ns []int64) [2]int64 {
	if len(ns) == 0 {
		return [2]int64{}
	}
	slices.Sort(ns)
	return [2]int64{ns[(len(ns)-1)/2], ns[(len(ns)*95-1)/100]}
}
func (s *samples) summary(t totals) *stats {
	v := &stats{First: percentiles(s.first), Elapsed: percentiles(s.elapsed)}
	if t.Read+t.Input > 0 {
		v.Hit = float64(t.Read) / float64(t.Read+t.Input)
	}
	if s.duration > 0 {
		v.Speed = float64(s.tokens) * 1000 / float64(s.duration)
	}
	return v
}

func (r *request) prefill() float64 {
	if r.TTFT <= r.Queued {
		return 0
	}
	return float64(r.Input) * 1000 / float64(r.TTFT-r.Queued)
}

func compare(a, b *request, order string) int {
	switch order {
	case "id":
		return cmp.Compare(a.ID, b.ID)
	case "who":
		return cmp.Compare(cmp.Or(a.Member, a.Agent), cmp.Or(b.Member, b.Agent))
	case "model":
		return cmp.Compare(a.Model, b.Model)
	case "sess":
		return cmp.Compare(a.Session, b.Session)
	case "kind":
		return cmp.Compare(a.Kind, b.Kind)
	case "ep":
		return cmp.Compare(a.Path, b.Path)
	case "status":
		return cmp.Compare(a.Status, b.Status)
	case "ctx":
		return cmp.Compare(a.Input+a.Read, b.Input+b.Read)
	case "cached":
		return cmp.Compare(a.Read, b.Read)
	case "fresh":
		return cmp.Compare(a.Input, b.Input)
	case "stream":
		rank := func(x *request) int {
			if x.Stream == nil {
				return -1
			}
			if *x.Stream {
				return 1
			}
			return 0
		}
		return cmp.Compare(rank(a), rank(b))
	case "fill":
		return cmp.Compare(a.prefill(), b.prefill())
	case "out":
		return cmp.Compare(a.Output, b.Output)
	case "dc":
		return cmp.Compare(a.DecodeMS, b.DecodeMS)
	case "gen":
		return cmp.Compare(a.Speed, b.Speed)
	case "wait":
		return cmp.Compare(a.Queued, b.Queued)
	case "ttft":
		return cmp.Compare(a.TTFT, b.TTFT)
	case "ms":
		return cmp.Compare(a.MS, b.MS)
	case "bytes":
		return cmp.Compare(a.Up+a.Down, b.Up+b.Down)
	case "cost":
		if a.Cost != nil && b.Cost != nil {
			return cmp.Compare(*a.Cost, *b.Cost)
		}
		if a.Cost != nil {
			return 1
		}
		if b.Cost != nil {
			return -1
		}
		return 0
	case "flag":
		if a.Failed != b.Failed {
			if a.Failed {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Status, b.Status)
	default:
		return cmp.Compare(a.At, b.At)
	}
}

func markRedo(rows []request) {
	type lane struct{ session, provider, model, sub, kind string }
	prior := map[lane]int{}
	for i := len(rows) - 1; i >= 0; i-- {
		x := &rows[i]
		n := x.Input + x.Read
		if n == 0 || x.Failed || x.Canceled || x.tried {
			continue
		}
		k := lane{x.Session, x.Provider, x.Model, x.sub, x.Kind}
		prev := prior[k]
		if x.Session != "" {
			prior[k] = n
		}
		if n < 10000 {
			continue
		}
		if n*10 >= 7*prev {
			x.Redo = max(0, min(n, prev)-x.Read)
		}
		switch {
		case x.Read*20 > n:
			if x.Redo >= 5000 && x.Redo*4 >= n {
				x.Waste = "part"
			}
		case x.Redo > 0:
			x.Waste = "redo"
		case prev == 0 && x.Session != "":
			x.Waste = "first"
		default:
			x.Waste = "none"
		}
	}
}
