package sessions

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/yetone/magpie/internal/ident"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/steady"
)

// ownNameKeys are the members of a session's records that name the provider
// a turn went to, or its model with the provider before it.
var ownNameKeys = map[string]bool{
	"provider": true, "providerID": true, "providerId": true, "provider_id": true, "modelProvider": true, "vendor": true,
	"model": true, "modelID": true, "modelId": true, "model_id": true, "modelRef": true,
}

// saidKeys hold what was said in a session or passed to a tool, never
// touched.
var saidKeys = map[string]bool{
	"arguments": true, "args": true, "input": true, "output": true, "content": true, "result": true, "text": true, "parameters": true,
}

var oldOwnName = lazyre.New(`^((?:custom|custom_provider):)?` + legacy.Agents + `(-(?:responses|anthropic|gemini|systemone|images))?($|[/:])`)

// newOwnName is v, a provider or a model in agent's records, by the name it
// has now: a route in DeepSeek Harness, one of its own provider's too, is
// MegaPie's for the same protocol.
func newOwnName(agent, v string) string {
	if agent == "dsh" {
		if id, proto, ok := ident.DshRoute(v); ok && id == legacy.Agents {
			return ident.ID + proto
		}
	}
	return oldOwnName.ReplaceAllString(v, "${1}"+ident.ID+"${2}${3}")
}

// OwnNames is what MoveOwnNames did.
type OwnNames struct {
	Sessions int // files and database rows changed
	Left     int // files left for another time: in use, or not to be written
}

// MoveOwnNames has the agents' old sessions name MegaPie's provider by the
// id it has now, so an agent that looks up the provider of a session it
// resumes finds it. Codex's keep theirs (agent.codexID). A session written
// in the last minute, or open in an agent, is left for the next time, as
// are those of the agents in but, which still use the old id.
func MoveOwnNames(but []string) (done OwnNames, err error) {
	var paths []string
	agents := map[string]string{} // by path
	for _, l := range [][]file{piFiles(), raftFiles(), stepcodeFiles(), ompFiles(), droidFiles(), kimiFiles(), grokFiles(), minimaxFiles(), dshFiles(),
		openCodeJSONFiles(filepath.Join(OpenCodeDir(), "storage")), liveagentFiles(), clineFiles(), workbuddyFiles(), workbuddyAIFiles(), codebuddyFiles()} {
		for _, f := range l {
			if f.readOnly || f.cold {
				continue
			}
			if slices.Contains(but, f.agent) {
				done.Left++
				continue
			}
			paths = append(paths, f.path)
			agents[f.path] = f.agent
			if s := strings.TrimSuffix(f.path, ".jsonl") + ".settings.json"; f.agent == "droid" && fileExists(s) {
				paths = append(paths, s)
			}
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	var old []string
	for _, p := range paths {
		if !fileExists(p) {
			continue
		}
		if has, err := namesOld(agents[p], p); err != nil {
			done.Left++
		} else if has {
			old = append(old, p)
		}
	}
	open := openFiles(old)
	var errs []error
	for _, p := range old {
		if open[p] {
			done.Left++
			continue
		}
		switch did, err := moveNamesIn(agents[p], p); {
		case errors.Is(err, ErrActive):
			done.Left++
		case err != nil:
			done.Left++
			errs = append(errs, err)
		case did:
			done.Sessions++
		}
	}
	type base struct{ agent, path string }
	dbs := []base{{"opencode", openCodeDB()}, {"alma", almaDB()}, {"omb", ombDB()}, {"zcode", zcodeDB()}}
	for _, d := range HermesDirs() {
		dbs = append(dbs, base{"hermes", filepath.Join(d, "state.db")})
	}
	for _, b := range dbs {
		p := b.path
		if !fileExists(p) {
			continue
		}
		if slices.Contains(but, b.agent) {
			done.Left++
			continue
		}
		n, err := moveNamesInDB(b.agent, p)
		if err != nil {
			done.Left++
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
		}
		done.Sessions += n
	}
	return done, errors.Join(errs...)
}

// eachBatch gives do a session file's text a part at a time: a zstd frame
// of a packed one, else the whole file.
func eachBatch(path string, do func(b []byte) (more bool, err error)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if !packed(path) {
		b, err := io.ReadAll(f)
		if err == nil {
			_, err = do(b)
		}
		return err
	}
	dec := frameDecoders.Get().(*zstd.Decoder)
	defer frameDecoders.Put(dec)
	r := bufio.NewReader(f)
	var text []byte
	for {
		frame, _, err := readFrame(r, nil, 0)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if frame == nil {
			continue // a skippable one
		}
		if text, err = dec.DecodeAll(frame, text[:0]); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if more, err := do(text); err != nil || !more {
			return err
		}
	}
}

func namesOld(agent, path string) (has bool, err error) {
	err = eachBatch(path, func(b []byte) (bool, error) {
		_, n := renameOwn(agent, b)
		has = n > 0
		return !has, nil
	})
	return has, err
}

// moveNamesIn writes path again with the names in it moved, its frames and
// its time as they were.
func moveNamesIn(agent, path string) (bool, error) {
	was, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if time.Since(was.ModTime()) < time.Minute {
		return false, ErrActive
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".megapie-")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	var enc *zstd.Encoder
	if packed(path) {
		if enc, err = zstd.NewWriter(nil); err != nil {
			return false, err
		}
		defer enc.Close()
	}
	changed := 0
	err = eachBatch(path, func(b []byte) (bool, error) {
		out, n := renameOwn(agent, b)
		changed += n
		if enc != nil {
			out = enc.EncodeAll(out, nil)
		}
		_, err := tmp.Write(out)
		return true, err
	})
	if err != nil || changed == 0 {
		return false, err
	}
	if err := errors.Join(tmp.Chmod(was.Mode().Perm()), tmp.Sync(), tmp.Close(), os.Chtimes(tmp.Name(), was.ModTime(), was.ModTime())); err != nil {
		return false, err
	}
	// written to meanwhile: its agent has it
	if now, err := os.Stat(path); err != nil || now.Size() != was.Size() || !now.ModTime().Equal(was.ModTime()) {
		return false, ErrActive
	}
	return true, steady.Rename(tmp.Name(), path)
}

// renameOwn is b of agent's, JSON or a line of it each, with the old name of
// MegaPie's provider made its new one where a record names the provider or model of a
// turn, and how many it made. Every other byte stays.
func renameOwn(agent string, b []byte) ([]byte, int) {
	if !bytes.Contains(b, []byte(legacy.Agents)) {
		return b, 0
	}
	type level struct{ object, said bool }
	var (
		stack []level
		out   []byte
		from  int
		n     int
		key   string // the member whose value comes next
		isKey bool
	)
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '{', '[':
			said := len(stack) > 0 && stack[len(stack)-1].said || saidKeys[key]
			stack = append(stack, level{b[i] == '{', said})
			key, isKey = "", b[i] == '{'
		case '}', ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			key, isKey = "", false
		case ',':
			key, isKey = "", len(stack) > 0 && stack[len(stack)-1].object
		case '\n':
			// a line that isn't whole JSON says nothing of the next
			if bytes.HasPrefix(b[i+1:], []byte("{")) {
				stack, key, isKey = stack[:0], "", false
			}
		case '"':
			start := i + 1
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
			if i >= len(b) {
				break
			}
			v := string(b[start:i])
			if isKey {
				key, isKey = v, false
				continue
			}
			if len(stack) > 0 && !stack[len(stack)-1].said && ownNameKeys[key] {
				if now := newOwnName(agent, v); now != v {
					out = append(append(out, b[from:start]...), now...)
					from = i
					n++
				}
			}
		}
	}
	if n == 0 {
		return b, 0
	}
	return append(out, b[from:]...), n
}

// moveNamesInDB is moveNamesIn for a database of sessions: each text column
// that holds a record, or is itself one of ownNameKeys.
func moveNamesInDB(agent, path string) (n int, err error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(2000)&_txlock=immediate")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cols, err := rowsOf(tx, `SELECT m.name, c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND m.sql NOT LIKE 'CREATE VIRTUAL%' AND m.sql NOT LIKE '%WITHOUT ROWID%' AND m.name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return 0, err
	}
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	for _, c := range cols {
		table, col := q(c[0]), q(c[1])
		plain := ownNameKeys[c[1]]
		if saidKeys[c[1]] {
			continue
		}
		rows, err := rowsOf(tx, `SELECT rowid, `+col+` FROM `+table+` WHERE typeof(`+col+`) = 'text' AND instr(`+col+`, '`+legacy.Agents+`') > 0`)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			now := r[1]
			if t := strings.TrimSpace(now); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
				b, _ := renameOwn(agent, []byte(now))
				now = string(b)
			} else if plain {
				now = newOwnName(agent, now)
			}
			if now == r[1] {
				continue
			}
			if _, err := tx.Exec(`UPDATE `+table+` SET `+col+` = ? WHERE rowid = ?`, now, r[0]); err != nil {
				return 0, err
			}
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, tx.Commit()
}

func rowsOf(tx *sql.Tx, query string) (out [][2]string, err error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r [2]string
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// openFiles are those of paths a program has open. Windows says so itself,
// by turning the rename away.
func openFiles(paths []string) map[string]bool {
	out := map[string]bool{}
	if runtime.GOOS == "windows" || len(paths) == 0 {
		return out
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
		if r, err := filepath.EvalSymlinks(p); err == nil {
			want[r] = true
		}
	}
	lsof := "lsof"
	if runtime.GOOS == "darwin" {
		lsof = "/usr/sbin/lsof"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, _ := proc.Ask(ctx, lsof, "-nP", "-u", fmt.Sprint(os.Getuid()), "-Fn")
	for l := range strings.Lines(string(b)) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(l), "n"); ok && want[p] {
			out[p] = true
		}
	}
	for _, p := range paths {
		if r, err := filepath.EvalSymlinks(p); err == nil && out[r] {
			out[p] = true
		}
	}
	return out
}
