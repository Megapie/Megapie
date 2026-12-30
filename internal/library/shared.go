package library

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// What the Instructions and Rules markets on usemagpie.ai
// (internal/libshare) read of the library and add to it: one rule or one
// set of instructions as it is shared, which of them are still here, and
// one taken from the market.

// SharedSub is one sub-rule of a shared set of instructions: its path in
// the set (InstrSet.Subs) and its Markdown text, in order.
type SharedSub struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// SetNamed is the name, main text and ordered sub-rules of the set of
// instructions id; the first set's name is "".
func SetNamed(id string) (name, text string, subs []SharedSub, err error) {
	mu.Lock()
	defer mu.Unlock()
	l, err := load()
	if err != nil {
		return "", "", nil, err
	}
	if !l.hasSet(id) {
		return "", "", nil, fmt.Errorf("there is no set %q", id)
	}
	s := l.setFor(id)
	if len(s.Subs) > 0 {
		subs = make([]SharedSub, 0, len(s.Subs))
		for _, n := range s.Subs {
			subs = append(subs, SharedSub{Name: n, Text: readText(subPath(id, n))})
		}
	}
	return s.Name, setText(l.textPath(id)), subs, nil
}

// SharedItems are the sets' ids in the library now;
// ok is false when the library doesn't read, which is never "none".
func SharedItems() (sets map[string]bool, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	l, err := load()
	if err != nil {
		return nil, false
	}
	sets = map[string]bool{}
	for _, s := range l.sets() {
		sets[s.ID] = true
	}
	return sets, true
}

// AddSet adds a set of instructions called name with text and optional
// ordered sub-rules, as New set does: switched on when no set on gives
// the agents any text, else off until the user switches it on. Its id
// comes back.
func AddSet(name, text string, subs ...SharedSub) (string, *Result, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, errors.New("a new set needs a name")
	}
	if strings.TrimSpace(text) == "" {
		return "", nil, errors.New("the set has no text")
	}
	var cleanSubs []SharedSub
	if len(subs) > 0 {
		seen := make([]string, 0, len(subs))
		cleanSubs = make([]SharedSub, 0, len(subs))
		for _, sub := range subs {
			n, err := checkSubName(sub.Name)
			if err != nil {
				return "", nil, err
			}
			if subIndex(seen, n) >= 0 {
				return "", nil, fmt.Errorf("duplicate sub-rule %q", n)
			}
			seen = append(seen, n)
			cleanSubs = append(cleanSubs, SharedSub{Name: n, Text: sub.Text})
		}
	}
	var id string
	res, err := changeInstructions(func(l *Library) error {
		base := fixSetID(name)
		id = base
		for i := 2; l.hasSet(id); i++ {
			id = fixSetID(base + "-" + strconv.Itoa(i))
		}
		if err := l.changeSets(InstructionsChange{Create: &InstrSet{ID: id, Name: name}, Texts: map[string]*string{id: &text}}); err != nil {
			return err
		}
		for _, sub := range cleanSubs {
			if err := l.changeSubs(InstructionsChange{SubAdd: &SubChange{Set: id, Name: sub.Name, Text: sub.Text}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return id, res, nil
}
