package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/edit"
)

// A library plugin that is a Pi package (piManifest), given to Pi in a
// project, is an entry of `packages` in the project's .pi/settings.json: the
// plugin's folder, which Pi loads from there (#7243). PiRecs are the entries
// magpie wrote, the only ones it takes out, and only while they are still as
// it wrote them. Any other entry is the user's and is left as it is.
//
//	<project>/.pi/settings.json   {"packages": ["/…/library/plugins/demo"]}

const piSettingsRel = ".pi/settings.json"

// PiRec is a package entry magpie wrote in a project: Entry as it is now.
type PiRec struct {
	Source string          `json:"source"`
	Entry  json.RawMessage `json:"entry"`
}

// keepPluginPiRecs leaves only the records of plugins' folders. An older
// magpie recorded packages given by source here too; their entries stay in
// the project's file as the user's, and so does a file made for them.
func (p *Project) keepPluginPiRecs() {
	p.PiRecs = slices.DeleteFunc(p.PiRecs, func(r PiRec) bool {
		return r.Source != pluginDir(filepath.Base(r.Source))
	})
	if len(p.PiRecs) == 0 {
		p.PiRecs = nil
		p.MadeFiles = slices.DeleteFunc(p.MadeFiles, func(f string) bool { return f == piSettingsRel })
	}
}

func piIDOf(s string) string {
	if id := piSourceID(s); id != "" {
		return id
	}
	return "local:" + filepath.ToSlash(filepath.Clean(s))
}

// projectPiList is the project's packages entries; the file not there is an
// empty list, one that can't be read an error (unknown, never empty).
func projectPiList(abs string) ([]json.RawMessage, error) {
	doc, err := readJSONObject(abs)
	if err != nil {
		return nil, err
	}
	r := gjson.GetBytes(doc, "packages")
	if !r.Exists() || r.Type == gjson.Null {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(r.Raw), &list); err != nil {
		return nil, fmt.Errorf("%s: packages isn't a list: it is left as it is", abs)
	}
	return list, nil
}

func piIndex(list []json.RawMessage, source string) int {
	id := piIDOf(source)
	return slices.IndexFunc(list, func(r json.RawMessage) bool {
		pk, ok := piPackageOf(r)
		return ok && piIDOf(pk.Source) == id
	})
}

// syncProjectPi writes the plugins the project gives Pi into its
// .pi/settings.json and takes out what magpie wrote that it no longer does.
func (l *Library) syncProjectPi(p *Project, fail func(what string, err error)) {
	want := l.projectPiWanted(p)
	if len(want) == 0 && len(p.PiRecs) == 0 {
		return
	}
	abs := filepath.Join(p.Dir, filepath.FromSlash(piSettingsRel))
	if err := p.inside(abs); err != nil {
		fail("pi", err)
		return
	}
	list, err := projectPiList(abs)
	if err != nil {
		fail("pi", err)
		return
	}
	changed := false
	var recs []PiRec
	for _, rec := range p.PiRecs {
		i := piIndex(list, rec.Source)
		if i < 0 {
			continue // the user took it out
		}
		if canonical(list[i]) != canonical(rec.Entry) {
			fail("pi:"+rec.Source, fmt.Errorf("%s has been changed since MegaPie wrote %s: it's left as it is", piSettingsRel, rec.Source))
			continue
		}
		if !slices.Contains(want, rec.Source) {
			list = slices.Delete(list, i, i+1)
			changed = true
			continue
		}
		recs = append(recs, rec)
	}
	for _, dir := range want {
		// one the project declares already loads as it is
		if piIndex(list, dir) >= 0 {
			continue
		}
		e, _ := json.Marshal(dir)
		list = append(list, e)
		recs = append(recs, PiRec{Source: dir, Entry: e})
		changed = true
	}
	if changed {
		if !exists(abs) && len(list) > 0 {
			if err := p.mkdirs(filepath.Dir(abs)); err != nil {
				fail("pi", err)
				return
			}
			if !slices.Contains(p.MadeFiles, piSettingsRel) {
				p.MadeFiles = append(p.MadeFiles, piSettingsRel)
			}
		}
		var err error
		if len(list) == 0 {
			err = edit.DelJSON(abs, "packages")
		} else {
			err = edit.SetJSON(abs, edit.KV{Path: "packages", Value: list})
		}
		if err != nil {
			fail("pi", err)
			return
		}
	}
	p.PiRecs = recs
	if len(recs) == 0 {
		p.PiRecs = nil
		p.dropMadeFile(piSettingsRel)
	}
}

// piManifest says whether a folder is a Pi package: a package.json with a
// `pi` object (skills, extensions, prompts, themes).
func piManifest(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	return gjson.GetBytes(b, "pi").IsObject()
}

// projectPiWanted are the folders of the library's plugins the project
// gives Pi that are Pi packages, sorted, each once however often it is
// applied.
func (l *Library) projectPiWanted(p *Project) []string {
	var want []string
	for name, agents := range p.Plugins {
		b := l.plugin(name)
		if b == nil || b.Off || !slices.Contains(agents, "pi") {
			continue
		}
		if dir := pluginDir(name); piManifest(dir) {
			want = append(want, dir)
		}
	}
	sort.Strings(want)
	return want
}
