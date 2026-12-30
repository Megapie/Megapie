package library

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/lazyre"
)

// A skill linked from a folder is linked from a folder of the computer it
// was added on (GenevaVelm7852 on X: Ubuntu and Windows 11 with one
// library). Another computer's C:\Users\me\skills\x, or /home/me/skills/x,
// isn't there here, so a sync or a backup put the files that came with it
// in a folder of the library's own and dropped this computer's link to its
// own folder: an edit there no longer reached the agents, and this
// computer then carried the other's folder as its own.
//
// Put keeps this computer's folder instead (ownFolder), when what came in
// is a folder that isn't here:
//
//   - the same path in this computer's home (homeHere), when
//     the folder is there: linked from there, as a folder that is here is;
//   - else the folder this computer has the skill from already, when it
//     is there: a link to it stays, and a copy of it in the library takes
//     the files that came in, as before, keeping its own folder.
//
// What came in is kept as Shared, which Collect carries in Source's place:
// each computer keeps its folder, and a sync never goes back and forth
// over whose it is. A skill with no folder here comes in as before.

// ownFolder is the folder source this computer keeps for a skill that
// came in from a folder that isn't here, and whether the library links
// it from there (else it keeps a copy of it, written from what came in):
// nil when the folder is here, isn't a folder, or this
// computer has none to keep.
func (l *Library) ownFolder(c *CarriedSkill) (*Source, bool) {
	src := c.Source
	if src == nil || src.Kind != "folder" || src.Dir == "" || isDir(src.Dir) {
		return nil, false
	}
	if d, ok := homeHere(src.Dir); ok && isDir(d) {
		return &Source{Kind: "folder", Dir: d}, true
	}
	cur := l.skill(c.Name)
	if cur == nil || cur.Source == nil || cur.Source.Kind != "folder" || cur.Source.Dir == "" || !isDir(cur.Source.Dir) {
		return nil, false
	}
	own := *cur.Source
	return &own, linksTo(skillDir(c.Name), own.Dir)
}

// linksTo says whether link is a link to dir.
func linksTo(link, dir string) bool {
	to, err := os.Readlink(link)
	return err == nil && filepath.Clean(appdir.Current(to)) == filepath.Clean(appdir.Current(dir))
}

// carriedSource is the source Collect carries for s: the other
// computers' folder while this computer has its own.
func carriedSource(s *Skill) *Source {
	if s.Shared != nil && s.Source != nil && s.Source.Kind == "folder" {
		return s.Shared
	}
	return s.Source
}

// unixHome and winHome are a user's home at the start of a path:
// /Users/<name>, /home/<name> or /root on a Mac or Linux,
// <drive>:\Users\<name> on Windows.
var unixHome = lazyre.New(`^(/Users/[^/]+|/home/[^/]+|/root)(/|$)`)
var winHome = lazyre.New(`(?i)^([A-Z]:[\\/]Users[\\/][^\\/]+)([\\/]|$)`)

// homeHere is p read in this computer's home: a path in another user's
// home, on either system, put in this one's, when that is where the file
// or folder is here and nothing is where p says. p itself otherwise, so
// nothing is ever pointed at a path that isn't here.
func homeHere(p string) (string, bool) {
	h := home()
	if h == "" {
		return p, false
	}
	m := unixHome.FindStringSubmatchIndex(p)
	if m == nil {
		m = winHome.FindStringSubmatchIndex(p)
	}
	if m == nil {
		return p, false
	}
	if other := p[m[2]:m[3]]; other == h || strings.EqualFold(filepath.Clean(other), filepath.Clean(h)) {
		return p, false
	}
	// the file system's own separators: a home is a real folder here
	rest := filepath.FromSlash(strings.ReplaceAll(p[m[3]:], `\`, "/"))
	here := strings.TrimRight(h, `/\`) + rest
	if _, err := os.Stat(p); err == nil {
		return p, false
	}
	if _, err := os.Stat(here); err != nil {
		return p, false
	}
	return here, true
}
