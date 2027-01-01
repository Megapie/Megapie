package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/desktopdir"
	"github.com/yetone/magpie/internal/desktopiso"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/provider"
)

// dueNamesKey, in the stash, holds the agents still to be moved to
// MegaPie's names, by id: null for one whose config has the old names, else
// what to set it to again, for one taken off them and not yet on the new.
// Not there (rather than {}) until the user asks for the move. A new setup
// has {} from its first start.
const dueNamesKey = "names.due"

// offNamesKey, in the stash, holds the agent being taken off the old names,
// by id, with what it was set to: its config may be written by now or not.
const offNamesKey = "names.off"

// dueSessionsKey is there while the agents' sessions are to be moved too.
const dueSessionsKey = "names.sessions"

// NamesDue says whether agents were set up under the old name, and the user
// hasn't asked for them to be moved (TakeNames).
func NamesDue() bool {
	s := stashShared()
	return s[dueNamesKey] == "" && (len(s) > 0 || len(appliedLoad()) > 0)
}

// TakeNames has StartNames move them.
func TakeNames() {
	if NamesDue() {
		due := dueNames()
		if magpieID != legacy.Agents {
			defer useID(legacy.Agents)()
		}
		for _, a := range All() {
			// one MegaPie joined without setting any of its fields (Aside)
			// is in no record
			if _, ok := due[a.ID]; !ok && a.Wired() {
				due[a.ID] = nil
			}
		}
		saveDueNames(due, nil)
		stash(map[string]string{dueSessionsKey: "due"})
	}
}

// SessionsDue says whether the agents' sessions are to be moved still, and
// SessionsMoved that they were.
func SessionsDue() bool { return stashShared()[dueSessionsKey] != "" }
func SessionsMoved()    { forget(dueSessionsKey) }

// NamesWaiting are the ids of the agents not moved yet.
func NamesWaiting() []string {
	if NamesDue() {
		return nil
	}
	return slices.Sorted(maps.Keys(dueNames()))
}

// namesMu is held while the agents are moved, by one MegaPie at a time: each
// `megapie mcp hub` an agent runs is a start too, and one that ends its wait
// looks at every file again.
var namesMu = filelock.Mutex{Path: func() string { return stashPath() + ".names.lock" }, Locked: filememo.Forget}

// StartNames has agents known by their old name while NamesDue, for this
// process's life. Else it moves the ones still to be moved, and answers
// their names, the folders it renamed and the names of those left. To be
// run before anything else reads an agent.
func StartNames() (moved, folders, waiting []string) {
	if NamesDue() {
		useID(legacy.Agents)
		return nil, nil, nil
	}
	if len(dueNames()) == 0 && !SessionsDue() {
		return nil, nil, nil
	}
	namesMu.Lock()
	defer namesMu.Unlock()
	if SessionsDue() {
		folders = moveDesktopFolders()
	}
	moved, waiting = moveNamesDue()
	return moved, folders, waiting
}

// moveDesktopFolders renames the folders of the Claude Desktop MegaPie runs
// on its own, while that isn't running, with a link left at the old names.
func moveDesktopFolders() (moved []string) {
	home, err := os.UserHomeDir()
	if err != nil || desktopdir.OS != "darwin" {
		return nil
	}
	data := filepath.Join(home, "Library", "Application Support", desktopdir.IsolatedName)
	code := filepath.Join(home, ".claude-megapie-desktop")
	if !legacy.InUse(data) && !legacy.InUse(code) {
		return nil
	}
	if on, err := desktopiso.Running(legacy.Folder(data)); err != nil || on {
		log.Printf("%s and %s keep their old names while %s runs (%v)", data, code, desktopiso.Name, err)
		return nil
	}
	for _, p := range []string{data, code} {
		if !legacy.InUse(p) {
			continue
		}
		// its MCP servers' sign-ins, which Claude Code keeps by its path
		done, err := provider.CarryClaudeDir(legacy.Folder(p), p)
		if err == nil {
			err = legacy.Rename(p, func(target, link string) error { return os.Symlink(filepath.Base(target), link) })
			done(err == nil)
		}
		if err != nil {
			log.Printf("renaming %s: %v", legacy.Folder(p), err)
			continue
		}
		moved = append(moved, p)
	}
	return moved
}

var oldValue = lazyre.New(`^((?:custom|custom_provider):)?` + legacy.Agents + `(-[a-z]+)?($|[/:])`)

// newValue is a field's value with MegaPie's id in place of the old one.
func newValue(v string) string { return oldValue.ReplaceAllString(v, "${1}"+magpieID+"${2}${3}") }

func newValues(m map[string]string) {
	for k, v := range m {
		m[k] = newValue(v)
	}
}

// moveNamesDue moves the agents MegaPie set up under its old name to its own:
// each is taken off the old one as a Disconnect does, with what it had
// before put back, and set to the same models again. It answers the names
// of those it moved, and of those left. An agent that can't be moved now
// (its app is open) is tried again at the next
// start; the gateway takes the old names meanwhile.
func moveNamesDue() (moved, waiting []string) {
	due, off := dueNames(), stashedValues(offNamesKey)
	if len(due) == 0 {
		return nil, nil
	}
	list := func() map[string]*Agent {
		all := All()
		out := make(map[string]*Agent, len(all))
		for _, a := range all {
			out[a.ID] = a
		}
		return out
	}
	back := useID(legacy.Agents)
	was := list()
	on := map[string]bool{}
	for id := range due {
		on[id] = was[id] != nil && was[id].Wired()
	}
	back()
	now := list()
	failed := func(id string, err error) {
		log.Printf("%s: moving it off the old name, tried again at the next start: %v", now[id].Name, err)
		waiting = append(waiting, now[id].Name)
	}
	did := map[string]bool{}
	// all of them off before any is on again: two that share a config
	// (OpenCode and OpenChamber) keep the provider they find there
	var ready []string
	for _, id := range slices.Sorted(maps.Keys(due)) {
		a := now[id]
		if a == nil {
			appliedNewNames(id) // gone from this MegaPie
			delete(due, id)
			continue
		}
		var err error
		if id == "codex" {
			did[id], err = moveCodexNames(a.Dir)
		} else if off[id] != nil || due[id] == nil && on[id] && (!a.Wired() || wiredByAddress(id)) {
			// else off MegaPie, or on it by nothing that names it: the next
			// Sync writes the rest
			err = was[id].takeOffNames(due, off[id], on[id])
		}
		if err != nil {
			failed(id, err)
			continue
		}
		ready = append(ready, id)
	}
	for _, id := range ready {
		a := now[id]
		if vals := due[id]; vals != nil {
			if err := a.onNames(vals); err != nil {
				failed(id, err)
				continue
			}
			did[id] = true
		}
		appliedNewNames(id)
		delete(due, id)
		if did[id] {
			moved = append(moved, a.Name)
			log.Printf("%s: %s names megapie now", a.Name, a.Path)
		}
	}
	if err := saveDueNames(due, nil); err != nil {
		log.Printf("the agents moved off the old name are looked at again at the next start: %v", err)
	}
	return moved, waiting
}

// wiredByAddress says the agent counts any provider at MegaPie's address as
// MegaPie's, so it reads as Wired by the new name with the old one there.
func wiredByAddress(id string) bool {
	return slices.Contains([]string{"codebuddy", "kun", "nowledge-mem", "stepcode"}, id)
}

// takeOffNames takes the agent, when it is on the old names, off them, and
// leaves in due what to set it to again. vals is what it was set to, when a
// start noted that and ended before it was done. It is noted before the
// config is written: a start ended between the two left the agent off
// MegaPie for good.
func (a *Agent) takeOffNames(due map[string]map[string]string, vals map[string]string, on bool) error {
	values := func() map[string]string {
		defer useID(legacy.Agents)()
		return a.Values()
	}
	if vals == nil {
		vals = values()
		newValues(vals)
		if err := saveDueNames(due, map[string]map[string]string{a.ID: vals}); err != nil {
			return err
		}
	}
	back := useID(legacy.Agents)
	var err error
	if on {
		err = a.offNames()
	} else if a.ListOnly && a.Unwire != nil {
		// a start ended with its models off the old name, its list not
		err = a.Unwire()
	}
	back()
	if err != nil {
		return err
	}
	if a.Native == nil {
		// what taking it off left as it was isn't MegaPie's to set
		after := values()
		maps.DeleteFunc(vals, func(key, v string) bool { return newValue(after[key]) == v })
	}
	due[a.ID] = vals
	return saveDueNames(due, nil)
}

// offNames takes the agent off MegaPie as Disconnect does, without the
// user's say in it (Disconnected).
func (a *Agent) offNames() error {
	if a.Native != nil {
		plan, err := a.Native.Disconnect()
		if err != nil {
			return err
		}
		return a.Native.Execute(plan)
	}
	rec := appliedOf(a.ID)
	off := func(in *Agent) error { _, err := in.takeOff(rec); return err }
	whole := a.whole
	if whole == nil {
		whole = func(do func(*Agent) error) error { return do(a) }
	}
	if err := whole(off); err != nil {
		return err
	}
	a.forgetSetUp()
	return nil
}

// onNames puts the agent on what offNames took it off, its models before
// the rest: setting one can set another field with it.
func (a *Agent) onNames(vals map[string]string) error {
	if a.Native != nil {
		if err := a.Native.Connect(); err != nil {
			return err
		}
	}
	for _, models := range []bool{true, false} {
		for _, f := range a.Fields {
			v, ok := vals[f.Key]
			if model := v != magpieID && (prefixed(v) || magpieValue(a, f, v, vals)); !ok || model != models {
				continue
			}
			if a.Values()[f.Key] == v {
				record(a.ID, f.Key, v)
			} else if err := a.Apply(f.Key, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// moveCodexNames gives MegaPie's files in the Codex home dir its name.
// Codex's provider keeps its id (codexID), so its threads stay as they are.
func moveCodexNames(dir string) (bool, error) {
	var did bool
	for _, end := range []string{"-models.json", "-desktop-models.json", ".config.toml"} {
		from, to := filepath.Join(dir, legacy.Agents+end), filepath.Join(dir, magpieID+end)
		if fi, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) || err == nil && !fi.Mode().IsRegular() {
			continue
		} else if err != nil {
			return did, err
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		b, err := os.ReadFile(from)
		if err != nil {
			return did, err
		}
		// both there until the config names the new one: a Codex that
		// starts between the two finds its list
		if err := edit.WriteAtomic(to, b); err != nil {
			return did, err
		}
		did = true
	}
	for _, name := range []string{"config.toml", codexProfileFile} {
		path := filepath.Join(dir, name)
		v, _ := edit.GetTOMLTop(path, "model_catalog_json")
		for _, end := range []string{"-models.json", "-desktop-models.json"} {
			head, ok := strings.CutSuffix(v, legacy.Agents+end)
			if !ok || head != "" && !strings.HasSuffix(head, "/") && !strings.HasSuffix(head, `\`) {
				continue
			}
			if err := edit.SetTOMLTop(path, edit.KV{Path: "model_catalog_json", Value: head + magpieID + end}); err != nil {
				return did, err
			}
		}
	}
	if did {
		for _, end := range []string{"-models.json", "-desktop-models.json", ".config.toml"} {
			os.Remove(filepath.Join(dir, legacy.Agents+end))
		}
	}
	return did, nil
}

// dueNames are the agents still to move. The first look finds every agent
// set up so far, and gives what is remembered of those switched off the new
// names.
func dueNames() map[string]map[string]string {
	if stashShared()[dueNamesKey] != "" {
		return stashedValues(dueNamesKey)
	}
	due := map[string]map[string]string{}
	for id := range appliedLoad() {
		due[id] = nil
	}
	kv := map[string]string{}
	for k, v := range stashShared() {
		if id, ok := strings.CutSuffix(k, ".connect.was"); ok {
			due[id] = nil
		}
		if strings.HasSuffix(k, ".reconnect") && !strings.HasPrefix(k, "codex") {
			var rec reconnection
			if json.Unmarshal([]byte(v), &rec) == nil {
				newValues(rec.Magpie)
				b, _ := json.Marshal(rec)
				kv[k] = string(b)
			}
		}
	}
	stash(kv)
	saveDueNames(due, nil)
	return due
}

// stashedValues are the agents' values the stash has at key, by id.
func stashedValues(key string) map[string]map[string]string {
	m := map[string]map[string]string{}
	json.Unmarshal([]byte(stashShared()[key]), &m)
	return m
}

// appliedNewNames has the record of what MegaPie set on the agent by its new
// name. Until the agent is moved the record keeps the old one, which says
// MegaPie set it up (setUp).
func appliedNewNames(id string) {
	if id == "codex" {
		return
	}
	appliedMu.Lock()
	defer appliedMu.Unlock()
	m := appliedLoad()
	if a, ok := m[id]; ok {
		newValues(a.Fields)
		appliedSave(m)
	}
}

// saveDueNames notes the agents still to be moved, and off as the one being
// taken off the old names, if any is.
func saveDueNames(due, off map[string]map[string]string) error {
	b, _ := json.Marshal(due)
	kv := map[string]string{dueNamesKey: string(b), offNamesKey: ""}
	if off != nil {
		b, _ = json.Marshal(off)
		kv[offNamesKey] = string(b)
	}
	return stashSave(kv)
}
