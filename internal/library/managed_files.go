package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/jsonc"
	"github.com/yetone/magpie/internal/edit"
)

// canonical is a JSON value written one way, its keys sorted, for two
// entries to be told the same however each was spaced.
func canonical(raw []byte) string {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func readJSONObject(path string) ([]byte, error) {
	raw, err := edit.Read(path)
	if err != nil {
		return nil, err
	}
	raw = edit.TrimBOM(raw)
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	j := jsonc.ToJSON(raw)
	if !json.Valid(j) {
		return nil, fmt.Errorf("%s isn't JSON MegaPie can read: it is left as it is", path)
	}
	if !gjson.ParseBytes(j).IsObject() {
		return nil, fmt.Errorf("%s isn't a JSON object: it is left as it is", path)
	}
	return j, nil
}

// samePath is whether two paths are the same file.
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(filepath.Dir(a))
	rb, err2 := filepath.EvalSymlinks(filepath.Dir(b))
	return err1 == nil && err2 == nil && filepath.Base(a) == filepath.Base(b) && ra == rb
}

type managedFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Hash string `json:"hash"`
}

// yamlStr is s as a YAML scalar: JSON's quoted string is one.
func yamlStr(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func managedFileHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// ownFile is a file of its own magpie wants an agent to have, for the
// library's item called name: at path, with what body renders.
type ownFile struct {
	name, path string
	body       func() []byte
}

// syncOwnFiles writes each file wanted, and takes out every one magpie
// wrote before (had) that is wanted no more, A file still as magpie wrote it (its hash) is magpie's
// to rewrite or remove; one the user changed is theirs from then on; one
// by that name magpie didn't write is never touched, and is a problem
// under noun:name, unless it says what magpie would write, when it is
// taken as magpie's. It returns what magpie wrote, sorted by path.
func syncOwnFiles(t *Target, noun string, had []managedFile, want []ownFile, b *backups, res *Result) []managedFile {
	id := t.Agent.ID
	wanted := map[string]*ownFile{} // path → the file wanted there
	for i := range want {
		wanted[want[i].path] = &want[i]
	}
	done := map[string]bool{}
	var kept []managedFile
	write := func(name, path string, body []byte) bool {
		if err := b.keep(id, path); err != nil {
			res.fail(id, noun+":"+name, err)
			return false
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			res.fail(id, noun+":"+name, err)
			return false
		}
		if err := edit.WriteAtomic(path, body); err != nil {
			res.fail(id, noun+":"+name, err)
			return false
		}
		res.changed(id)
		return true
	}
	for _, f := range had {
		cur, err := os.ReadFile(f.Path)
		switch {
		case os.IsNotExist(err):
			// gone: written again below if it is still wanted
			continue
		case err != nil:
			// can't tell whether it is still magpie's: left, and kept on
			// record, untouched
			res.fail(id, noun+":"+f.Name, err)
			kept = append(kept, f)
			done[f.Path] = true
			continue
		case managedFileHash(cur) != f.Hash:
			// changed since magpie wrote it: the user's from now on, which
			// the loop below says if the library still wants that name
			continue
		}
		w := wanted[f.Path]
		if w == nil {
			if err := b.keep(id, f.Path); err != nil {
				res.fail(id, noun+":"+f.Name, err)
				kept = append(kept, f)
				continue
			}
			if err := os.Remove(f.Path); err != nil && !os.IsNotExist(err) {
				res.fail(id, noun+":"+f.Name, err)
				kept = append(kept, f)
				continue
			}
			res.changed(id)
			continue
		}
		done[f.Path] = true
		body := w.body()
		if !bytes.Equal(cur, body) && !write(w.name, f.Path, body) {
			kept = append(kept, f)
			continue
		}
		kept = append(kept, managedFile{Name: w.name, Path: f.Path, Hash: managedFileHash(body)})
	}
	for _, w := range want {
		if done[w.path] {
			continue
		}
		body := w.body()
		cur, err := os.ReadFile(w.path)
		switch {
		case err == nil && bytes.Equal(cur, body):
			// the same as magpie would write: taken as magpie's
		case err == nil:
			res.fail(id, noun+":"+w.name, fmt.Errorf("%s has a %s of its own at %s, which MegaPie leaves as it is", t.Agent.Name, ownNoun[noun], w.path))
			continue
		case !os.IsNotExist(err):
			res.fail(id, noun+":"+w.name, err)
			continue
		default:
			if !write(w.name, w.path, body) {
				continue
			}
		}
		kept = append(kept, managedFile{Name: w.name, Path: w.path, Hash: managedFileHash(body)})
	}
	slices.SortFunc(kept, func(x, y managedFile) int { return strings.Compare(x.Path, y.Path) })
	return kept
}

// ownNoun is how a problem names what is in the agent's way.
var ownNoun = map[string]string{"command": "slash command", "subrule": "sub-rule"}

func frontmatter(kv [][2]string, body string) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	for _, p := range kv {
		if p[0] == "" {
			b.WriteString(p[1] + "\n") // a key as a file wrote it
			continue
		}
		b.WriteString(p[0] + ": " + p[1] + "\n")
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimRight(body, "\n") + "\n")
	return []byte(b.String())
}
