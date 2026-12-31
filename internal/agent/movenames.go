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
		saveDueNames(due)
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

// StartNames has agents known by their old name while NamesDue, for this
// process's life. Else it moves the ones still to be moved, and answers
// their names, the folders it renamed and the names of those left. To be
// run before anything else reads an agent.
func StartNames() (moved, folders, waiting []string) {
	if NamesDue() {
		useID(legacy.Agents)
		return nil, nil, nil
	}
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
	due := dueNames()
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
		} else if due[id] == nil && on[id] && (!a.Wired() || wiredByAddress(id)) {
			// else off MegaPie, or on it by nothing that names it: the next
			// Sync writes the rest
			var vals map[string]string
			back := useID(legacy.Agents)
			vals, err = was[id].offNames()
			back()
			if err == nil {
				newValues(vals)
				due[id] = vals
				saveDueNames(due)
			}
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
	saveDueNames(due)
	return moved, waiting
}

// wiredByAddress says the agent counts any provider at MegaPie's address as
// MegaPie's, so it reads as Wired by the new name with the old one there.
func wiredByAddress(id string) bool {
	return slices.Contains([]string{"codebuddy", "kun", "nowledge-mem", "stepcode"}, id)
}

// offNames takes the agent off MegaPie as Disconnect does, without the
// user's say in it (Disconnected), and answers what it was set to.
func (a *Agent) offNames() (map[string]string, error) {
	if a.Native != nil {
		before := a.Values()
		plan, err := a.Native.Disconnect()
		if err != nil {
			return nil, err
		}
		return before, a.Native.Execute(plan)
	}
	rec := appliedOf(a.ID)
	var before map[string]string
	off := func(in *Agent) (err error) {
		before, err = in.takeOff(rec)
		return err
	}
	whole := a.whole
	if whole == nil {
		whole = func(do func(*Agent) error) error { return do(a) }
	}
	if err := whole(off); err != nil {
		return nil, err
	}
	set, after := map[string]string{}, a.Values()
	for _, f := range a.Fields {
		if v := before[f.Key]; v != after[f.Key] {
			set[f.Key] = v
		}
	}
	a.forgetSetUp()
	return set, nil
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
	due := map[string]map[string]string{}
	if s := stashShared()[dueNamesKey]; s != "" {
		json.Unmarshal([]byte(s), &due)
		return due
	}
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
	saveDueNames(due)
	return due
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

func saveDueNames(due map[string]map[string]string) {
	b, _ := json.Marshal(due)
	stash(map[string]string{dueNamesKey: string(b)})
}
