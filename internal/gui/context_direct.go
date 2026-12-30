package gui

import (
	"sync"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

type ctxDirect struct {
	Analysis     *directAnalysis `json:"analysis,omitempty"`
	Agent        string          `json:"agent"`
	Calls        int             `json:"calls"`
	Input        int             `json:"input"`
	Output       int             `json:"output"`
	CacheRead    int             `json:"cacheRead"`
	CacheWrite   int             `json:"cacheWrite"`
	CacheUnknown int             `json:"cacheUnknown"`
}

type directAnalysis struct {
	Median   int     `json:"median"`
	Growth   int     `json:"growth"`
	PeakFill float64 `json:"peakFill"`
}

type directSamples struct {
	inputs, growth []int
	next           map[string]int
	peak           float64
}

var lastDirect struct {
	sync.Mutex
	key   string
	stamp uint64
	at    time.Time
	cards []ctxDirect
}

func directContext(days int) []ctxDirect {
	if ownSessionsOff() {
		return nil
	}
	now := time.Now().In(gateway.HistoryZone())
	var p usage.Period
	switch days {
	case 1:
		p = usage.Today
	case 7:
		p = usage.Week
	case 30:
		p = usage.Month
	default:
		p, _ = usage.RangeOf(now.AddDate(0, 0, 1-days).Format(time.DateOnly), now.Format(time.DateOnly))
	}
	lastDirect.Lock()
	defer lastDirect.Unlock()
	analyze := settings.Load().DirectContext
	key := settings.Dir() + "|" + string(p) + "|" + now.Format(time.DateOnly) + "|" + now.Location().String()
	if analyze {
		key += "|analysis"
	}
	stamp, ok := usage.SourcesStamp(p, now.Location())
	if ok && key == lastDirect.key && stamp == lastDirect.stamp && time.Since(lastDirect.at) < ctxAgain {
		return lastDirect.cards
	}
	cards := directCards(p, now, analyze)
	if ok {
		lastDirect.key, lastDirect.stamp, lastDirect.at, lastDirect.cards = key, stamp, now, cards
	}
	return cards
}

func directCards(p usage.Period, now time.Time, analyze bool) []ctxDirect {
	var visit func(string, string, string, int)
	samples := map[string]*directSamples{}
	if analyze {
		windows := map[string]int{}
		visit = func(agent, session, model string, input int) {
			s := samples[agent]
			if s == nil {
				s = &directSamples{next: map[string]int{}}
				samples[agent] = s
			}
			s.inputs = append(s.inputs, input)
			if session != "" {
				if growth := s.next[session] - input; growth > 0 {
					s.growth = append(s.growth, growth)
				}
				s.next[session] = input
			}
			w, ok := windows[model]
			if !ok {
				w = provider.ListedWindow(catalog.Model{ID: model})
				windows[model] = w
			}
			if w > 0 && input <= w {
				s.peak = max(s.peak, float64(input)/float64(w))
			}
		}
	}
	var cards []ctxDirect
	for _, a := range usage.DirectByAgent(p, now, visit) {
		card := ctxDirect{
			Agent: a.ID, Calls: a.Calls, Input: a.Input, Output: a.Output,
			CacheRead: a.CacheRead, CacheWrite: a.CacheWrite, CacheUnknown: a.CacheUnknown,
		}
		if s := samples[a.ID]; s != nil {
			card.Analysis = &directAnalysis{Median: median(s.inputs), Growth: median(s.growth), PeakFill: s.peak}
		}
		cards = append(cards, card)
	}
	return cards
}
