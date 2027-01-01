package sessions

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// What a record says a turn went to is renamed; what was said, or passed to
// a tool, is not.
func TestRenameOwn(t *testing.T) {
	for in, want := range map[string]string{
		`{"provider":"magpie","model":"magpie/a/b"}`:                        `{"provider":"megapie","model":"megapie/a/b"}`,
		`{"provider": "magpie-responses"}`:                                  `{"provider": "megapie-responses"}`,
		`{"model":"custom:magpie/a/b","provider":"custom_provider:magpie"}`: `{"model":"custom:megapie/a/b","provider":"custom_provider:megapie"}`,
		`{"model":{"providerID":"magpie","modelID":"a/b"}}`:                 `{"model":{"providerID":"megapie","modelID":"a/b"}}`,
		`{"provider":"remote-magpie","model":"magpie-9/x"}`:                 `{"provider":"remote-magpie","model":"magpie-9/x"}`,
		`{"cwd":"/git/magpie","name":"magpie"}`:                             `{"cwd":"/git/magpie","name":"magpie"}`,
		`{"content":[{"provider":"magpie"}],"provider":"magpie"}`:           `{"content":[{"provider":"magpie"}],"provider":"megapie"}`,
		`{"arguments":{"model":"magpie/a"},"model":"magpie/a"}`:             `{"arguments":{"model":"magpie/a"},"model":"megapie/a"}`,
		`{"text":"\"provider\":\"magpie\""}`:                                `{"text":"\"provider\":\"magpie\""}`,
		"{\"a\":[\n{\"provider\":\"magpie\"}\n{\"provider\":\"magpie\"}\n":  "{\"a\":[\n{\"provider\":\"megapie\"}\n{\"provider\":\"megapie\"}\n",
	} {
		if got, _ := renameOwn("pi", []byte(in)); string(got) != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

// A session of dsh's names the route it is on: Magpie's for a provider, or
// beside one of the user's, is MegaPie's of the same protocol now, which is
// all dsh has to find. The same names in another agent are the user's.
func TestRenameOwnRoutesInDsh(t *testing.T) {
	for was, want := range map[string]string{
		"magpie":                       "megapie",
		"magpie-responses":             "megapie-responses",
		"magpie-by-deepseek":           "megapie",
		"magpie-by-openai--responses":  "megapie-responses",
		"magpie-by-x-gemini--gemini":   "megapie-gemini",
		"magpie-by-my-responses":       "megapie",
		"magpie-gateway":               "megapie",
		"magpie-gateway-anthropic":     "megapie-anthropic",
		"magpie-gateway-by-a--gemini":  "megapie-gemini",
		"magpie-mine":                  "magpie-mine",
		"megapie-by-kept--responses":   "megapie-by-kept--responses",
		"deepseek-official":            "deepseek-official",
		"magpie-by-openai--responsesx": "magpie-by-openai--responsesx",
	} {
		got, _ := renameOwn("dsh", []byte(`{"source":{"provider":"`+was+`","model":"a/b"}}`))
		if string(got) != `{"source":{"provider":"`+want+`","model":"a/b"}}` {
			t.Errorf("%s: %s, want %s", was, got, want)
		}
	}
	if got, n := renameOwn("pi", []byte(`{"provider":"magpie-gateway"}`)); n != 0 {
		t.Errorf("a provider of the user's in Pi is now %s", got)
	}
}

// A dsh session, packed a batch a frame, keeps its frames, its time and
// everything else in it.
func TestMoveOwnNamesInDsh(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DSH_HOME", home)
	dir := filepath.Join(home, "sessions", "--w--", "s1")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "session.v3.jsonl.zstd")
	enc, _ := zstd.NewWriter(nil)
	var b []byte
	b = enc.EncodeAll([]byte(`{"type":"session","id":"s1","cwd":"/w"}`+"\n"), b)
	b = enc.EncodeAll([]byte(`{"type":"assistant/message","data":{"provider":"magpie","content":"see \"provider\":\"magpie\""}}`+"\n"), b)
	os.WriteFile(path, b, 0o600)

	if done, err := MoveOwnNames(nil); err != nil || done != (OwnNames{Left: 1}) {
		t.Fatalf("one written just now: %+v, %v", done, err)
	}
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(path, at, at)
	if done, err := MoveOwnNames(nil); err != nil || done != (OwnNames{Sessions: 1}) {
		t.Fatalf("%+v, %v", done, err)
	}
	var frames []string
	if err := eachBatch(path, func(b []byte) (bool, error) { frames = append(frames, string(b)); return true, nil }); err != nil {
		t.Fatal(err)
	}
	want := []string{`{"type":"session","id":"s1","cwd":"/w"}` + "\n", `{"type":"assistant/message","data":{"provider":"megapie","content":"see \"provider\":\"magpie\""}}` + "\n"}
	if strings.Join(frames, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", frames)
	}
	if fi, _ := os.Stat(path); !fi.ModTime().Equal(at) || fi.Mode().Perm() != 0o600 {
		t.Fatalf("time %v, mode %v", fi.ModTime(), fi.Mode())
	}
	before, _ := os.ReadFile(path)
	if done, err := MoveOwnNames(nil); err != nil || done != (OwnNames{}) {
		t.Fatalf("again: %+v, %v", done, err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("written again with nothing to move")
	}
}

func TestMoveOwnNamesInDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE message (id TEXT PRIMARY KEY, data TEXT, model TEXT, content TEXT)`,
		`INSERT INTO message VALUES ('1', '{"providerID":"magpie","text":"magpie"}', 'magpie/a/b', '{"provider":"magpie"}')`,
		`INSERT INTO message VALUES ('2', '{"providerID":"openai"}', 'gpt', 'magpie')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := moveNamesInDB("opencode", path); err != nil || n != 2 {
		t.Fatalf("%d, %v", n, err)
	}
	var data, model, content string
	if err := db.QueryRow(`SELECT data, model, content FROM message WHERE id = '1'`).Scan(&data, &model, &content); err != nil {
		t.Fatal(err)
	}
	if data != `{"providerID":"megapie","text":"magpie"}` || model != "megapie/a/b" || content != `{"provider":"magpie"}` {
		t.Fatal(data, model, content)
	}
}
