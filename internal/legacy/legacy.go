// Package legacy is what MegaPie does for a computer it, or the magpie it
// was forked from, ran on under the name magpie: its folders, its Mac
// bundle id and its launch agents. Everything that knows an old name of
// those is here, so support for them ends by deleting this package and
// its calls.
//
// The names plugins, agents and links use (package.json's "magpie",
// engines.magpie, MAGPIE_*, magpie://, /v1/magpie) aren't old names: they
// are the interface shared with magpie, and stay where they are used.
package legacy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	folder = "magpie"
	// BundleID was the Mac app's id, and the label of its open at login.
	BundleID = "com.yetone.magpie"
	// ServeLabel was the label of the Mac's background service.
	ServeLabel = "com.yetone.magpie.serve"
	// AutostartEntry and RunValue are what opened it at login on Linux and
	// Windows.
	AutostartEntry = "magpie.desktop"
	Unit           = "magpie.service"
	RunValue       = "magpie"
	// Token was gateway.Token, still in agents' configs not written since
	// and in what users pasted into an app.
	Token = "magpie"
	// MarkTag was edit.MarkTag, and FileMark opened a file made for an agent.
	MarkTag  = "magpie: "
	FileMark = "// magpie: written by magpie"
	// Agents was the provider id and model prefix agents knew MegaPie by.
	Agents = "magpie"
)

// Mark is a line or word MegaPie marks what it wrote with, as magpie wrote
// it.
func Mark(mark string) string { return strings.ReplaceAll(mark, "MegaPie", "magpie") }

// Marked says whether s holds mark, MegaPie's or magpie's.
func Marked(s, mark string) bool { return strings.Contains(s, mark) || strings.Contains(s, Mark(mark)) }

// Remark is s with magpie's marks made MegaPie's.
func Remark(s string, marks ...string) string {
	for _, m := range marks {
		s = strings.ReplaceAll(s, Mark(m), m)
	}
	return s
}

// Desktop and DesktopCode are the folders of the Claude Desktop MegaPie runs
// on its own (desktopdir.Isolated) and of its Code tab.
const (
	Desktop     = "Claude-Magpie-3p"
	DesktopCode = ".claude-magpie-desktop"
)

func oldOf(p string) string {
	name := folder
	switch filepath.Base(p) {
	case "Claude-MegaPie-3p":
		name = Desktop
	case ".claude-megapie-desktop":
		name = DesktopCode
	}
	return filepath.Join(filepath.Dir(p), name)
}

// found keeps what Folder found: it is asked on every path MegaPie makes.
// Only a folder that is there is kept, and Rename forgets them all.
var found struct {
	sync.Mutex
	at map[string]string
}

// Folder is where the folder p is now: p, or the one named magpie beside
// it, for a setup not moved yet (Rename).
func Folder(p string) string {
	found.Lock()
	defer found.Unlock()
	if at, ok := found.at[p]; ok {
		return at
	}
	at, there := look(p)
	if there {
		if found.at == nil || len(found.at) >= 64 { // many only under tests
			found.at = map[string]string{}
		}
		found.at[p] = at
	}
	return at
}

func look(p string) (at string, there bool) {
	if InUse(p) {
		return oldOf(p), true
	}
	_, err := os.Lstat(p)
	return p, err == nil
}

// InUse says whether p's folder is still the one named magpie, which
// Rename would rename.
func InUse(p string) bool {
	old := oldOf(p)
	_, err := os.Lstat(old)
	return err == nil && !linksTo(old, p) && absentOrEmpty(p)
}

// Apart is the folder named magpie beside p when both hold files, "" when
// not.
func Apart(p string) string {
	old := oldOf(p)
	if absentOrEmpty(old) || linksTo(old, p) || absentOrEmpty(p) {
		return ""
	}
	return old
}

// LinkDue says whether nothing is at the old name of p: Rename makes the
// link there, and moves nothing.
func LinkDue(p string) bool {
	_, err := os.Lstat(oldOf(p))
	return errors.Is(err, fs.ErrNotExist)
}

// Rename gives the folder named magpie the name p, and leaves a link to it
// at the old one: agents' configs, skill links, plugins and an older
// version keep the paths they have. With no folder yet p is made, so the
// link is there for a plugin that looks under magpie. Two folders with
// files in both are left as they are. A folder that can't be renamed (a
// mount, one held open on Windows) or linked stays where it was.
func Rename(p string, link func(target, link string) error) error {
	defer func() {
		found.Lock()
		found.at = nil
		found.Unlock()
	}()
	had := InUse(p)
	if !had && !LinkDue(p) {
		return nil
	}
	old := oldOf(p)
	if had {
		os.Remove(p) // empty (InUse), or not there
		if err := os.Rename(old, p); err != nil {
			return err
		}
	} else if _, err := os.Lstat(p); err != nil {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	if err := link(p, old); err != nil {
		if had {
			if back := os.Rename(p, old); back != nil {
				return fmt.Errorf("%w; and %s couldn't be renamed back to %s: %v", err, p, old, back)
			}
		}
		return err
	}
	return nil
}

// Current is path as it is under p, when it was written under the old
// name of p and that is a link to p now.
func Current(p, path string) string {
	old := oldOf(p)
	rest, ok := strings.CutPrefix(filepath.Clean(path), old)
	if !ok || rest != "" && !os.IsPathSeparator(rest[0]) || !linksTo(old, p) {
		return path
	}
	return p + rest
}

// Link is the link Rename left for p, "" when there is none.
func Link(p string) string {
	if old := oldOf(p); linksTo(old, p) {
		return old
	}
	return ""
}

// Names says whether s names MegaPie, by this name or the old one.
func Names(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "magpie") || strings.Contains(s, "megapie")
}

func absentOrEmpty(dir string) bool {
	es, err := os.ReadDir(dir)
	return errors.Is(err, fs.ErrNotExist) || err == nil && len(es) == 0
}

func linksTo(link, target string) bool {
	to, err := os.Readlink(link)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		to = strings.TrimPrefix(to, `\??\`)
	}
	if !filepath.IsAbs(to) {
		to = filepath.Join(filepath.Dir(link), to)
	}
	to, target = filepath.Clean(to), filepath.Clean(target)
	return to == target || runtime.GOOS == "windows" && strings.EqualFold(to, target)
}
