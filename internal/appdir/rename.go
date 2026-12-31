package appdir

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"

	"github.com/yetone/magpie/internal/lastgood"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/steady"
)

// Giving the folders of a setup made under the name magpie (Config, Cache,
// the logs' and SystemCache) MegaPie's name. The user asks for it (Settings › About, `megapie data rename`),
// and as with a move (AskMove) the MegaPie that starts next makes it.
const (
	renameAsked  = "rename.json"        // in Config: asked for
	renameResult = "rename-result.json" // in Config: why the last one wasn't made
	// Before ends the name Rename keeps a file of Config under as it was.
	Before = ".before-megapie"
)

// changed are the files of Config that lose what MegaPie doesn't have once
// the folder is its own (Contents, configclean).
var changed = []string{"settings.json", "providers.json", "caller-keys.json", "library.json", "plugins.json", "plugins.yml"}

// keepBefore copies them beside themselves.
func keepBefore(config string) error {
	for _, name := range changed {
		b, err := os.ReadFile(filepath.Join(config, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(config, name+Before), b, 0o600)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// renames counts the calls of Rename that may have changed what Config is.
var renames atomic.Uint32

// Renames goes up when Config may have changed under this process, for
// whoever keeps a path made from it.
func Renames() uint32 { return renames.Load() }

// bothNamed are Config and Cache, where a plugin made for magpie looks.
func bothNamed() []string { return []string{configNamed(), cacheNamed()} }

// allNamed are all the folders that were named magpie.
func allNamed() []string {
	all := append(bothNamed(), logsNamed(runtime.GOOS))
	if p, err := systemCacheNamed(); err == nil {
		all = append(all, p)
	}
	var out []string
	for _, p := range all {
		if !slices.Contains(out, p) { // one folder on Linux, or Windows
			out = append(out, p)
		}
	}
	return out
}

// restDue says whether Config was renamed by a MegaPie that left the logs
// and the system's cache folder named magpie: the user asked for those
// then. One that can't be made waits to be asked for again.
func restDue() bool {
	if Portable() != "" || legacy.Link(configNamed()) == "" {
		return false
	}
	r := RenameDue()
	return r != nil && r.Error == ""
}

// Magpies says whether Config is still the folder magpie made: the user
// hasn't had it renamed, and can go on with magpie.
func Magpies() bool { return Portable() == "" && legacy.InUse(configNamed()) }

// Apart is the folder magpie made when Config holds files as well, which
// Rename leaves as they are, "" when there is none.
func Apart() string {
	if Portable() != "" {
		return ""
	}
	return legacy.Apart(configNamed())
}

// Contents is what MegaPie writes to the JSON file at path in Config for v.
// While the folder is Magpies, what MegaPie doesn't have of the file there
// stays in it (legacy.Keep); read is how MegaPie reads that file.
func Contents[T any](path string, v T, read func([]byte) (T, error)) ([]byte, error) {
	marshal := func(v T) ([]byte, error) {
		b, err := json.MarshalIndent(v, "", "  ")
		return append(b, '\n'), err
	}
	b, err := marshal(v)
	if err != nil || !Magpies() {
		return b, err
	}
	was, err := steady.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !lastgood.Edited(was) {
		return b, nil // none yet, or one a crash emptied
	}
	if err != nil {
		return nil, err
	}
	was = bytes.TrimPrefix(was, []byte("\xef\xbb\xbf"))
	as, err := read(was)
	if err != nil {
		return nil, err
	}
	same, err := marshal(as)
	if err != nil {
		return nil, err
	}
	return legacy.Keep(was, same, b)
}

// Renaming is what there is to rename.
type Renaming struct {
	From    []string `json:"from"` // the folders still named magpie
	To      []string `json:"to"`   // and the name each gets
	Pending bool     `json:"pending,omitempty"`
	Error   string   `json:"error,omitempty"` // why the last one wasn't made
}

// RenameDue is what Rename would rename, nil for nothing.
func RenameDue() *Renaming {
	if Portable() != "" {
		return nil
	}
	var r Renaming
	for _, p := range allNamed() {
		if legacy.InUse(p) {
			r.From, r.To = append(r.From, legacy.Folder(p)), append(r.To, p)
		}
	}
	if r.From == nil {
		return nil
	}
	r.Pending = RenameWanted()
	if b, err := os.ReadFile(filepath.Join(Config(), renameResult)); err == nil {
		var was struct{ Error string }
		if json.Unmarshal(b, &was) == nil {
			r.Error = was.Error
		}
	}
	return &r
}

// RenameAsked says whether a rename is asked for, or left half made, to be
// made at the next start.
func RenameAsked() bool { return RenameWanted() || restDue() }

// RenameWanted says whether the user asked (AskRename).
func RenameWanted() bool {
	_, err := os.Stat(filepath.Join(Config(), renameAsked))
	return err == nil
}

// AskRename has Rename made when MegaPie next starts.
func AskRename() error {
	if hs, ok := holders(); ok {
		if o := notOurs(hs); len(o) > 0 {
			return &HeldError{Dir: Config(), Holders: o}
		}
	}
	return os.WriteFile(filepath.Join(Config(), renameAsked), []byte("{}\n"), 0o600)
}

// CancelRename forgets a rename asked for.
func CancelRename() error {
	if err := os.Remove(filepath.Join(Config(), renameAsked)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Carry has what the system keeps by Config's path follow a rename: given
// that path and the one Config is to have, it is run before Config is
// renamed, which isn't when it can't. What it answers is run after, told
// whether Config was.
type Carry func(from, to string) (done func(renamed bool), err error)

// RenamePending makes the rename AskRename asked for, once, as
// MovePending does. Nothing else of MegaPie's may be running.
func RenamePending(carry Carry) error {
	if !RenameAsked() {
		return nil
	}
	if err := CancelRename(); err != nil {
		return err
	}
	return Rename(carry)
}

// LinkOldNames gives a setup with nothing named magpie the links Rename
// leaves, for a plugin that looks there.
func LinkOldNames() error {
	if Portable() != "" {
		return nil
	}
	var errs []error
	for _, p := range bothNamed() {
		if legacy.LinkDue(p) {
			errs = append(errs, legacy.Rename(p, besideLink))
		}
	}
	return errors.Join(errs...)
}

// Rename renames the folders now, a link left at each old path. One that
// can't be renamed stays in use where it is, and why is kept for Settings.
// carry is nil for nothing to carry.
func Rename(carry Carry) error {
	if Portable() != "" {
		return errors.New("this MegaPie is portable: its files are in the data folder beside it")
	}
	if slices.ContainsFunc(bothNamed(), legacy.InUse) {
		waitFree()
	}
	if Magpies() {
		if err := keepBefore(Config()); err != nil {
			return renameFailed(err)
		}
		if carry != nil {
			done, err := carry(Config(), configNamed())
			if err != nil {
				return renameFailed(err)
			}
			defer func() { done(!Magpies()) }()
		}
	}
	defer renames.Add(1)
	var errs []error
	for _, p := range allNamed() {
		// the logs and the system's cache get a link for an installed
		// service's log and an older version, none where magpie had none
		if legacy.InUse(p) || slices.Contains(bothNamed(), p) {
			errs = append(errs, legacy.Rename(p, besideLink))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return renameFailed(err)
	}
	os.Remove(filepath.Join(Config(), renameResult))
	log.Printf("appdir: MegaPie's files are in %s now", Config())
	return nil
}

// renameFailed is err, kept for Settings.
func renameFailed(err error) error {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	os.WriteFile(filepath.Join(Config(), renameResult), b, 0o600)
	return err
}

// besideLink links link to target beside it, by name alone where the
// system allows it: a home that is moved or mounted elsewhere keeps it.
func besideLink(target, link string) error {
	if os.Symlink(filepath.Base(target), link) == nil {
		return nil
	}
	return dirLink(target, link)
}

// Current is path, one written before Rename in Config, as it is now.
func Current(path string) string {
	if Portable() != "" {
		return path
	}
	return legacy.Current(configNamed(), path)
}

// OldLinks are the links Rename left at the old paths: Config's, "" when
// there is none, and the others'.
func OldLinks() (config string, others []string) {
	if Portable() != "" {
		return "", nil
	}
	for _, p := range allNamed() {
		if l := legacy.Link(p); p == configNamed() {
			config = l
		} else if l != "" {
			others = append(others, l)
		}
	}
	return config, others
}
