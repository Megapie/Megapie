package usage

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Until 2026-12-27 the calls CC Switch's own history had, and those a plugin
// listed as its own, were written into the log, reported ones both. The rows
// stay, and a call that is in an agent's session file or another computer's
// shared day too is counted once.

// ccsDayRID begins the request ids of the rows a day CC Switch had summed up
// was split into, each at that day's local noon. Its other rows are a call
// each.
const ccsDayRID = "cc-switch-day:"

// ccsNear is how far apart CC Switch's time of a call and its session file's
// may be: CC Switch's own window for a call its proxy and a session file both
// recorded (services/usage_stats.rs, SESSION_PROXY_DEDUP_WINDOW_SECONDS).
const ccsNear = 10 * time.Minute

// fromCCSwitch says p was written from CC Switch's history.
func (c *rowChunk) fromCCSwitch(p *packedRow) bool {
	return c.Strings[c.text(p, 1)] == provider.CCSwitchUsage
}

// ccsDay is an agent's calls of a local day, as CC Switch sums them up:
// Claude Desktop's with Claude Code's.
type ccsDay struct {
	year  int
	month time.Month
	day   int
	agent string
}

func ccsDayOf(at time.Time, agent string) ccsDay {
	y, m, d := at.Local().Date()
	if agent = AgentOf(agent); agent == "claude-desktop" {
		agent = "claude"
	}
	return ccsDay{y, m, d, agent}
}

// matchCCSwitch adds to matched the session files' calls the log has from CC
// Switch's history, whose ids are CC Switch's own. One it kept as a call is
// the nearest within ccsNear that sent as much, the cache counted in, for CC
// Switch may split it from the input otherwise: of the same output if any is,
// and each once. Of a day it had summed up, every call of the agent's is.
func matchCCSwitch(gateways, chunks []*rowChunk, hints []*chunkHints, rows *chunkRows, skip, matched refSet) {
	type call struct {
		at     time.Time
		output int32
		ref    rowRef
		paired bool
	}
	prompt := func(p *packedRow) int64 { return int64(p.Tokens[0]) + int64(p.Tokens[2]) + int64(p.Tokens[3]) }
	kept, days := map[int64][]call{}, map[ccsDay]bool{}
	var from time.Time // no earlier call is one of CC Switch's
	since := func(at time.Time) {
		if from.IsZero() || at.Before(from) {
			from = at
		}
	}
	for _, c := range gateways {
		if !slices.ContainsFunc(c.Shapes, func(s [rowTexts]uint32) bool { return c.Strings[s[1]] == provider.CCSwitchUsage }) {
			continue
		}
		for i := range c.Rows {
			p := &c.Rows[i]
			switch {
			case !c.fromCCSwitch(p):
			case strings.HasPrefix(c.Strings[c.text(p, 11)], ccsDayRID):
				d := ccsDayOf(p.Time(), c.Strings[c.text(p, 0)])
				days[d] = true
				since(time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.Local))
			default:
				kept[prompt(p)] = append(kept[prompt(p)], call{at: p.Time(), output: p.Tokens[1]})
				since(p.Time().Add(-ccsNear))
			}
		}
	}
	if from.IsZero() {
		return
	}
	files := map[int64][]call{}
	for n, chunk := range chunks {
		if hints[n].latest.Before(from) {
			continue
		}
		if matchOpening != nil {
			matchOpening(chunk)
		}
		c := rows.of(chunk)
		for i := range c.Rows {
			p, ref := &c.Rows[i], rowRef{chunk, i}
			if skip.has(ref) || matched.has(ref) || p.Flags&16 != 0 {
				continue
			}
			if len(days) > 0 && days[ccsDayOf(p.Time(), c.Strings[c.text(p, 0)])] {
				matched.add(ref)
			} else if size := prompt(p); kept[size] != nil {
				files[size] = append(files[size], call{at: p.Time(), output: p.Tokens[1], ref: ref})
			}
		}
	}
	for size, calls := range kept {
		mine := files[size]
		slices.SortStableFunc(mine, func(a, b call) int { return a.at.Compare(b.at) })
		for _, sameOutput := range [...]bool{true, false} {
			for i := range calls {
				c := &calls[i]
				if c.paired {
					continue
				}
				var best *call
				j, _ := slices.BinarySearchFunc(mine, c.at.Add(-ccsNear), func(m call, at time.Time) int { return m.at.Compare(at) })
				for ; j < len(mine) && !mine[j].at.After(c.at.Add(ccsNear)); j++ {
					m := &mine[j]
					if m.paired || sameOutput && m.output != c.output {
						continue
					}
					if best == nil || m.at.Sub(c.at).Abs() < best.at.Sub(c.at).Abs() {
						best = m
					}
				}
				if best != nil {
					c.paired, best.paired = true, true
					matched.add(best.ref)
				}
			}
		}
	}
}

// pluginServed is plugin-served.json: the calls a plugin listed as its own,
// by request id, and when each was made, in Unix milliseconds.
var pluginServed = sync.OnceValue(func() map[string]int64 {
	return readPluginServed(filepath.Join(filepath.Dir(Path()), "plugin-served.json"))
})

func readPluginServed(path string) (served map[string]int64) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(b, &served)
	}
	if err != nil {
		log.Printf("reading usage history %s: %v", filepath.Base(path), err)
	}
	return served
}

// ownServed are the rids of plugin-served.json.
func ownServed() map[string]bool {
	out := map[string]bool{}
	for rid := range pluginServed() {
		out[rid] = true
	}
	return out
}

// ServedDays are the rids of the calls a plugin listed as its own from the
// day of since on, by the day they were made here, each day's sorted: what
// this computer's shared days say it served (SharedDay.Served).
func ServedDays(since time.Time) map[string][]string {
	from := since.Format(time.DateOnly)
	out := map[string][]string{}
	for rid, at := range pluginServed() {
		day := time.UnixMilli(at).Local().Format(time.DateOnly)
		if day >= from {
			out[day] = append(out[day], rid)
		}
	}
	for _, rids := range out {
		slices.Sort(rids)
	}
	return out
}
