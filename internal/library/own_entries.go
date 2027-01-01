package library

import (
	"maps"
	"slices"
)

// An agent may have a server of its own by the name of one the Library gives
// it. The Library's takes its place, in the agent's file or behind the
// router. The agent's own is kept in Library.Replaced meanwhile, and goes
// back into the file it was in once the agent is given none by that name.

// ownEntry is a server of an agent's own, as its file had it.
type ownEntry struct {
	File  string         `json:"file"`
	Name  string         `json:"name"`
	Entry map[string]any `json:"entry"`
}

// ownEntries are t's own servers by the name of s, one for each of its files
// that has one: neither an entry magpie wrote, for t or for another agent
// reading the file, nor s itself, as the Library has it or as magpie gives
// it to t, from the gateway at base too.
func (l *Library) ownEntries(t *Target, a *Applied, s *Server, base string) []ownEntry {
	if slices.Contains(a.MCP, s.Name) || l.sharerWrote(t, s.Name) {
		return nil
	}
	is := func(cur, s *Server) bool { return cur.same(s) || cur.same(t.MCP.withCmdVars(s)) }
	var out []ownEntry
	for _, f := range t.MCP.apart() {
		es, _ := f.entries() // one that can't be read isn't written over either
		e, there := es[s.Name]
		if !there {
			continue
		}
		if cur, ok := f.decode(s.Name, e); ok && (is(cur, s) || is(cur, t.asRun(s)) || servedAt(cur.URL, base, s.Name)) {
			continue
		}
		out = append(out, ownEntry{File: f.Path, Name: s.Name, Entry: e})
	}
	return out
}

// owes is whether a file of t's may have a server of its own to get back.
func (l *Library) owes(t *Target) bool {
	files := t.MCP.apart()
	return slices.ContainsFunc(l.Replaced, func(o ownEntry) bool {
		return slices.ContainsFunc(files, func(f *mcpFile) bool { return f.Path == o.File })
	})
}

// setAside keeps own, whose place the Library's server has just taken in the
// agent called id.
func (l *Library) setAside(own []ownEntry, id string, res *Result) {
	for _, o := range own {
		l.Replaced = append(slices.DeleteFunc(l.Replaced, func(x ownEntry) bool { return x.File == o.File && x.Name == o.Name }), o)
		res.tookPlace(o.Name, id)
	}
}

// tookPlace says the Library's server called name has the place of the own
// one of the agent called id.
func (r *Result) tookPlace(name, id string) {
	if r.Replaced == nil {
		r.Replaced = map[string][]string{}
	}
	if !slices.Contains(r.Replaced[name], id) {
		r.Replaced[name] = append(r.Replaced[name], id)
	}
}

// giveBack puts the servers of t's own back into its files, but those by a
// name of served, what t has from the Library, or of one that another agent
// reading the file has. One whose name the file has a server by again is
// forgotten.
func (l *Library) giveBack(t *Target, served []string, write func(what string, f func() error) bool) {
	files := t.MCP.apart()
	var kept []ownEntry
	for _, o := range l.Replaced {
		i := slices.IndexFunc(files, func(f *mcpFile) bool { return f.Path == o.File })
		if i < 0 || slices.Contains(served, o.Name) || l.sharerWrote(t, o.Name) {
			kept = append(kept, o)
			continue
		}
		es, err := files[i].entries()
		if es[o.Name] != nil {
			continue
		}
		if !write("mcp:"+o.Name, func() error {
			if err != nil {
				return err
			}
			return files[i].putBack(o)
		}) {
			kept = append(kept, o)
		}
	}
	l.Replaced = kept
}

// apart are the files f is written into, each as a file of its own.
func (f *mcpFile) apart() []*mcpFile {
	first := *f
	first.Also = nil
	out := append([]*mcpFile{&first}, f.also()...)
	if f.Format == fmtDsh {
		for _, p := range f.Also {
			out = append(out, &mcpFile{Path: p, Format: f.Format})
		}
	}
	return out
}

// putBack writes o into f, as the user had it.
func (f *mcpFile) putBack(o ownEntry) error {
	e := ownBack(o.Entry)
	var entry ordered
	for _, k := range slices.Sorted(maps.Keys(e)) {
		entry = append(entry, kv{k, e[k]})
	}
	if f.Format == fmtDsh {
		return dshInsert(f.Path, o.Name, "- insert:", "mcp-"+o.Name, entry)
	}
	return f.putEntry(&Server{Name: o.Name}, entry)
}
