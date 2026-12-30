package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tidwall/jsonc"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/edit"
)

// The packages of each Pi magpie knows of: this machine's. They are Pi's own to install and change (`pi install`, `pi
// config`); magpie reads them for the skills they bring (native.go) and the
// plugin check (plugin_scan_found.go), as Pi's package manager does
// (@earendil-works/pi-coding-agent 1.4.0, dist/core/package-manager.js): a
// package is an entry of settings.json's "packages", a source string or an
// object with that source and filters.

// PiPackage is one entry of a Pi's settings.json "packages".
type PiPackage struct {
	Source string
	Name   string
	Kind   string // npm, git or local
	On     bool
}

// piPlace is a Pi as this file reads it: its agent folder, and its home.
type piPlace struct {
	a     *agent.Agent
	dir   string
	home  string
	roots []string
}

// piPlaces are the Pis here.
func piPlaces() []piPlace {
	var out []piPlace
	for _, a := range detected() {
		if a.ID != "pi" || a.CLIMissing() {
			continue
		}
		out = append(out, piPlace{a: a, dir: a.Dir, home: home(), roots: piGlobalRoots()})
	}
	return out
}

func (p piPlace) settingsPath() string { return filepath.Join(p.dir, "settings.json") }

// settings reads the packages of p's settings.json; one that isn't there
// has none, one that can't be read or parsed is an error (unknown, never
// empty).
func (p piPlace) settings() ([]json.RawMessage, error) {
	raw, err := edit.Read(p.settingsPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var top struct {
		Packages []json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal(jsonc.ToJSON(raw), &top); err != nil {
		return nil, fmt.Errorf("%s: %w", p.settingsPath(), err)
	}
	return top.Packages, nil
}

// resolve is a path settings.json names, where magpie opens it: from the
// agent folder, ~ the Pi's home (resolvePathFromBase).
func (p piPlace) resolve(e string) string {
	e = strings.TrimSpace(e)
	switch {
	case e == "~":
		return p.home
	case strings.HasPrefix(e, "~/") || strings.HasPrefix(e, `~\`):
		return filepath.Join(p.home, filepath.FromSlash(e[2:]))
	case filepath.IsAbs(e):
		return e
	}
	return filepath.Join(p.dir, filepath.FromSlash(e))
}

func piIsPattern(s string) bool {
	return strings.HasPrefix(s, "!") || strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") || strings.ContainsAny(s, "*?")
}

// piGlob is a minimatch pattern as a regexp: ** any path, * and ? within
// one part, [..] a class.
func piGlob(g string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(g); i++ {
		c := g[i]
		switch {
		case c == '*' && i+1 < len(g) && g[i+1] == '*':
			i++
			if i+1 < len(g) && g[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '[':
			if j := strings.IndexByte(g[i:], ']'); j > 1 {
				cls := g[i+1 : i+j]
				if strings.HasPrefix(cls, "!") {
					cls = "^" + cls[1:]
				}
				b.WriteString("[" + cls + "]")
				i += j
			} else {
				b.WriteString(`\[`)
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile(`^$.`)
	}
	return re
}

// piResolveEntries is resolveExtensionEntries: the files a folder's
// package.json names under "pi.extensions" that are there, else its
// index.ts, else its index.js; nil for a folder that is no extension.
func piResolveEntries(dir string) []string {
	if raw, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var m struct {
			Pi struct {
				Extensions []string `json:"extensions"`
			} `json:"pi"`
		}
		if json.Unmarshal(raw, &m) == nil && len(m.Pi.Extensions) > 0 {
			var out []string
			for _, e := range m.Pi.Extensions {
				f := filepath.Join(dir, filepath.FromSlash(e))
				if _, err := os.Stat(f); err == nil {
					out = append(out, f)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	for _, n := range []string{"index.ts", "index.js"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return []string{filepath.Join(dir, n)}
		}
	}
	return nil
}

// piDirEntries is collectAutoExtensionEntries, for a folder settings.json
// lists: the folder as one extension, else each in it.
func piDirEntries(dir string) []string {
	if out := piResolveEntries(dir); out != nil {
		return out
	}
	var out []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		n := e.Name()
		if strings.HasPrefix(n, ".") || n == "node_modules" {
			continue
		}
		at := filepath.Join(dir, n)
		fi, err := os.Stat(at)
		if err != nil {
			continue
		}
		if fi.Mode().IsRegular() && (strings.HasSuffix(n, ".ts") || strings.HasSuffix(n, ".js")) {
			out = append(out, at)
		} else if fi.IsDir() {
			out = append(out, piResolveEntries(at)...)
		}
	}
	return out
}

// ---- packages ---------------------------------------------------------------

// piFilterKeys are a package entry's filters (PackageSource in
// settings-manager.d.ts).
var piFilterKeys = []string{"extensions", "skills", "prompts", "themes"}

// piPackageOf reads one "packages" entry: a source string, or an object
// with a source and filters. Off is every filter empty, which loads none
// of the package's resources.
func piPackageOf(r json.RawMessage) (PiPackage, bool) {
	pk := PiPackage{On: true}
	var s string
	if json.Unmarshal(r, &s) != nil {
		var o map[string]json.RawMessage
		if json.Unmarshal(r, &o) != nil || json.Unmarshal(o["source"], &s) != nil {
			return pk, false
		}
		empty := 0
		for _, k := range piFilterKeys {
			var l []string
			if v, ok := o[k]; ok && string(v) != "null" && json.Unmarshal(v, &l) == nil && len(l) == 0 {
				empty++
			}
		}
		pk.On = empty != len(piFilterKeys)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return pk, false
	}
	pk.Source = s
	pk.Name, _ = piPackageName(s)
	pk.Kind = piKind(s)
	return pk, true
}

// piKind is parseSource's type: npm:…, a git source (git:…, a URL, an
// ssh address), or a local path.
func piKind(s string) string {
	switch {
	case strings.HasPrefix(s, "npm:"):
		return "npm"
	case strings.HasPrefix(s, "git:"), strings.HasPrefix(s, "git@"),
		strings.HasPrefix(s, "https://"), strings.HasPrefix(s, "http://"),
		strings.HasPrefix(s, "ssh://"), strings.HasPrefix(s, "git://"):
		return "git"
	}
	return "local"
}

// piGitPlace is a git source's host and path, the folder Pi clones it to
// under <agent dir>/git (getGitInstallPath), without its ref.
func piGitPlace(s string) (host, p string) {
	s = strings.TrimPrefix(s, "git:")
	cut := func(x string) string {
		if i := strings.LastIndex(x, "@"); i > 0 && !strings.Contains(x[i:], "/") {
			return x[:i]
		}
		return x
	}
	switch {
	case strings.HasPrefix(s, "git@"):
		hp := strings.TrimPrefix(s, "git@")
		host, p, _ = strings.Cut(hp, ":")
		p = cut(p)
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", ""
		}
		host, p = u.Hostname(), cut(strings.TrimPrefix(u.Path, "/"))
	default:
		host, p, _ = strings.Cut(s, "/")
		p = cut(p)
	}
	return host, strings.TrimSuffix(strings.Trim(p, "/"), ".git")
}

// piIdentity is getPackageIdentity: one package however its source pins
// it, so it isn't written twice.
func (p piPlace) piIdentity(s string) string {
	if id := piSourceID(s); id != "" {
		return id
	}
	return "local:" + p.resolve(s)
}

// piSourceID is piIdentity for a package fetched from npm or git, the
// same in every Pi; "" for a local one, which is a folder of one Pi's.
func piSourceID(s string) string {
	switch piKind(s) {
	case "npm":
		n, _ := piPackageName(s)
		return "npm:" + n
	case "git":
		h, gp := piGitPlace(s)
		return "git:" + strings.ToLower(h) + "/" + gp
	}
	return ""
}

// packageDir is where Pi has pk on disk, "" when it hasn't.
func (p piPlace) packageDir(pk PiPackage) string {
	var dirs []string
	switch pk.Kind {
	case "npm":
		dirs = append(dirs, filepath.Join(p.dir, "npm", "node_modules", filepath.FromSlash(pk.Name)))
		for _, r := range p.roots {
			dirs = append(dirs, filepath.Join(r, filepath.FromSlash(pk.Name)))
		}
	case "git":
		h, gp := piGitPlace(pk.Source)
		if h == "" || gp == "" {
			return ""
		}
		dirs = append(dirs, filepath.Join(p.dir, "git", h, filepath.FromSlash(gp)))
	default:
		dirs = append(dirs, p.resolve(pk.Source))
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); err == nil {
			return d
		}
	}
	return ""
}
