// Package oldname moves a setup made under the name magpie to MegaPie's:
// its folders, what agents' configs call it, their old sessions and what
// the system kept for the app. The user asks for it (Settings › About,
// `megapie data rename`), the MegaPie that starts next makes it, and the
// window says once what was moved.
package oldname

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/update"
)

// Due is what there is to move.
type Due struct {
	appdir.Renaming
	// Agents is whether agents' configs, and with them their sessions, use
	// the old name.
	Agents bool `json:"agents,omitempty"`
	// Recordings says the config folder has some (Recordings).
	Recordings bool `json:"recordings,omitempty"`
}

// Recordings says whether the config folder has conversations Magpie
// recorded. It deleted them after a while. MegaPie records none and leaves
// those where they are.
func Recordings() bool {
	days, err := os.ReadDir(filepath.Join(appdir.Config(), RecordingsFolder))
	return len(days) > 0 || err != nil && !errors.Is(err, fs.ErrNotExist)
}

// RecordingsFolder is where Magpie kept them, in the config folder.
const RecordingsFolder = "gateway-conversations"

// Look is what there is to move, nil for nothing.
func Look() *Due {
	r, a := appdir.RenameDue(), agent.NamesDue()
	if r == nil && !a {
		return nil
	}
	d := &Due{Agents: a}
	if r != nil {
		d.Renaming, d.Recordings = *r, Recordings()
	}
	d.Pending = appdir.RenameWanted()
	return d
}

// offered is set once the user was asked whether to move it, in this run.
var offered atomic.Bool

// Offer is whether to ask the user to move it, as the app opens: once a run
// until it is moved.
func Offer() bool {
	if offered.Load() {
		return false
	}
	d := Look()
	return d != nil && !d.Pending
}

// Offered notes that the user was asked.
func Offered() { offered.Store(true) }

// Ask has it moved when MegaPie next starts.
func Ask() error {
	if Look() == nil {
		return errors.New("nothing is left under the old name")
	}
	return appdir.AskRename()
}

// Moved is what was moved, for the window to say once.
type Moved struct {
	At       int64    `json:"at"`
	Folders  []string `json:"folders,omitempty"` // where they are now
	Agents   []string `json:"agents,omitempty"`
	Sessions int      `json:"sessions,omitempty"`
	// Left is how many sessions, and Waiting which agents, are tried again
	// at the next start.
	Left    int      `json:"left,omitempty"`
	Waiting []string `json:"waiting,omitempty"`
	Error   string   `json:"error,omitempty"`
	Seen    bool     `json:"seen,omitempty"`
}

func resultPath() string { return filepath.Join(appdir.Config(), "migrated.json") }

var mu sync.Mutex

func read() (m Moved) {
	if b, err := os.ReadFile(resultPath()); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

func note(add func(*Moved)) {
	mu.Lock()
	defer mu.Unlock()
	m := read()
	if m.Seen {
		m = Moved{}
	}
	m.At = time.Now().Unix()
	add(&m)
	b, _ := json.MarshalIndent(m, "", "\t")
	if err := edit.WriteAtomic(resultPath(), b); err != nil {
		log.Println("noting what was moved off the old name:", err)
	}
}

// running is true while sessions are being moved.
var running struct {
	sync.Mutex
	on bool
}

// Unseen is what was moved and the user hasn't been told of, nil while it
// is still being moved.
func Unseen() *Moved {
	running.Lock()
	defer running.Unlock()
	if running.on {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	if m := read(); m.At != 0 && !m.Seen {
		return &m
	}
	return nil
}

// See notes that the user was told.
func See() error {
	mu.Lock()
	defer mu.Unlock()
	m := read()
	if m.At == 0 {
		return nil
	}
	m.Seen = true
	b, _ := json.MarshalIndent(m, "", "\t")
	return edit.WriteAtomic(resultPath(), b)
}

// Folders renames the folders asked for (Ask), and has Agents move the
// rest. Before anything of MegaPie's is read, with no other one running.
func Folders() error {
	asked := appdir.RenameWanted()
	var to []string
	if r := appdir.RenameDue(); r != nil {
		to = r.To
	}
	err := appdir.RenamePending(provider.CarryClaudeAccounts)
	if asked {
		agent.TakeNames()
	}
	to = slices.DeleteFunc(to, func(p string) bool { return legacy.InUse(p) })
	if len(to) > 0 || err != nil {
		note(func(m *Moved) {
			m.Folders = append(m.Folders, to...)
			if m.Error = ""; err != nil {
				m.Error = err.Error()
			}
		})
	}
	return err
}

// Agents has the agents known by the name they are to have: the old one
// until the user asks, else each still on it is moved now.
func Agents() {
	names, folders, waiting := agent.StartNames()
	mu.Lock()
	was := read().Waiting
	mu.Unlock()
	if len(names)+len(folders) > 0 || len(waiting) > 0 && !slices.Equal(waiting, was) {
		note(func(m *Moved) {
			m.Agents, m.Folders, m.Waiting = append(m.Agents, names...), append(m.Folders, folders...), waiting
		})
	}
}

// Sessions moves the agents' old sessions, and drops what the system kept
// for the app under its old id. It can take a minute: beside the gateway.
func Sessions() {
	if !agent.SessionsDue() {
		return
	}
	running.Lock()
	if running.on {
		running.Unlock()
		return
	}
	running.on = true
	running.Unlock()
	defer func() {
		running.Lock()
		running.on = false
		running.Unlock()
	}()
	done, err := sessions.MoveOwnNames(agent.NamesWaiting())
	if err != nil {
		log.Println("moving the agents' sessions off the old name:", err)
	}
	log.Printf("agents' sessions: %d moved off the old name, %d left for the next start", done.Sessions, done.Left)
	if update.Bundle() != "" {
		for _, p := range legacy.AppLeft(appdir.AppID) {
			if err := proc.TrashPath(p); err != nil {
				log.Printf("%s, kept for the app's old id: %v", p, err)
			}
		}
	}
	if done.Left == 0 {
		agent.SessionsMoved()
	}
	if done.Sessions > 0 {
		note(func(m *Moved) { m.Sessions, m.Left = m.Sessions+done.Sessions, done.Left })
	}
}
