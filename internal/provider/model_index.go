package provider

import (
	"iter"
	"strings"
)

// entryOf locates a provider model, returning -1 when absent.
type entryOf func(pid, model string) int

// entriesBy is entryOf for entries, looked up in a map built once rather
// than by a pass over every entry for each member of each group.
func entriesBy(entries []Entry) entryOf {
	return indexModels(entries).last
}

// A held catalog shares its index across route checks. A one-off check
// outside a request only needs a pass over the entries.
func findListed(entries []Entry) entryOf {
	if holdingNow() {
		return indexedModels(entries).first
	}
	return func(pid, model string) int {
		for i := range entries {
			if entries[i].Provider.ID == pid && entries[i].Model == model {
				return i
			}
		}
		return -1
	}
}

// ModelIndex addresses a snapshot of the enabled providers' models. Entries are shared and read-only.
type ModelIndex struct {
	entries []Entry
	by      map[[2]string]int
	next    map[int]int
}

// ServedModels includes unlisted models, without the groups that can route to them.
func ServedModels() *ModelIndex { return indexedModels(providerEntries()) }

func indexedModels(entries []Entry) *ModelIndex {
	return heldFrom("entries by", entries, indexModels)
}

func indexModels(entries []Entry) *ModelIndex {
	x := &ModelIndex{entries: entries, by: make(map[[2]string]int, len(entries))}
	for i := len(entries) - 1; i >= 0; i-- {
		key := [2]string{entries[i].Provider.ID, entries[i].Model}
		if j, ok := x.by[key]; ok {
			if x.next == nil {
				x.next = make(map[int]int)
			}
			x.next[i] = j
		}
		x.by[key] = i
	}
	return x
}

func (x *ModelIndex) first(pid, model string) int {
	if i, ok := x.by[[2]string{pid, model}]; ok {
		return i
	}
	return -1
}

// Groups are built from the last listing of a model. A request reads the first matching entry.
func (x *ModelIndex) last(pid, model string) int {
	i := x.first(pid, model)
	for x.next[i] != 0 {
		i = x.next[i]
	}
	return i
}

// Lookup finds an exact provider and model pair, or nil.
func (x *ModelIndex) Lookup(pid, model string) *Entry {
	if i := x.first(pid, model); i >= 0 {
		return &x.entries[i]
	}
	return nil
}

// Named yields the matches in catalog order. A relay can list both "m" and
// "p/m", so "p/m" can be a qualified id and a model name in its own right.
func (x *ModelIndex) Named(pid, name string) iter.Seq[*Entry] {
	return func(yield func(*Entry) bool) {
		i, j := x.first(pid, name), -1
		if bare, ok := strings.CutPrefix(name, pid+"/"); ok {
			j = x.first(pid, bare)
		}
		for i >= 0 || j >= 0 {
			if i < 0 || j >= 0 && j < i {
				i, j = j, i
			}
			if !yield(&x.entries[i]) {
				return
			}
			if next, ok := x.next[i]; ok {
				i = next
			} else {
				i = -1
			}
		}
	}
}
