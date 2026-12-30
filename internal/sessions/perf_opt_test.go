package sessions

import (
	"bytes"

	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openBenchSQLite(b *testing.B, name, schema string) (*sql.DB, string) {
	b.Helper()
	p := filepath.Join(b.TempDir(), name)
	db, err := sql.Open("sqlite", p)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	if _, err := db.Exec(schema); err != nil {
		b.Fatal(err)
	}
	return db, p
}

func BenchmarkAlmaFilesWithUsage(b *testing.B) {
	tmp := b.TempDir()
	b.Setenv("HOME", tmp)
	b.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "cfg"))
	b.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	b.Setenv("APPDATA", filepath.Join(tmp, "cfg"))
	b.Cleanup(Reset)
	almaDir := AlmaDir()
	if err := os.MkdirAll(almaDir, 0o755); err != nil {
		b.Fatal(err)
	}
	p := filepath.Join(almaDir, "chat_threads.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, updated_at TEXT);
		CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, created_at TEXT);
		CREATE TABLE usage_records (id INTEGER PRIMARY KEY, thread_id TEXT, timestamp TEXT);
		CREATE INDEX idx_msg_thread ON chat_messages(thread_id);
	`); err != nil {
		db.Close()
		b.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		b.Fatal(err)
	}
	const threads, usagePer = 400, 15
	for i := range threads {
		tid := fmt.Sprintf("th_%04d", i)
		tx.Exec(`INSERT INTO chat_threads VALUES(?, ?, '2026-12-01T00:00:00Z')`, tid, "Chat "+tid)
		tx.Exec(`INSERT INTO chat_messages VALUES(?, ?, 'hello world', '2026-12-01T00:00:01Z')`, "m_"+tid, tid)
		for range usagePer {
			tx.Exec(`INSERT INTO usage_records(thread_id, timestamp) VALUES(?, '2026-12-01T00:01:00Z')`, tid)
		}
	}
	if err := tx.Commit(); err != nil {
		db.Close()
		b.Fatal(err)
	}
	db.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mu.Lock()
		got := almaFiles()
		mu.Unlock()
		if len(got) != threads {
			b.Fatalf("got %d, want %d", len(got), threads)
		}
	}
}

func BenchmarkZCodeTitleStamps(b *testing.B) {
	db, p := openBenchSQLite(b, "zcode.db", `
		CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, time_updated INTEGER);
		CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_updated INTEGER, data TEXT);
	`)
	tx, _ := db.Begin()
	const n = 250
	files := make([]file, n)
	want := make(map[string]bool, n)
	for i := range n {
		sid := fmt.Sprintf("s_%04d", i)
		tx.Exec(`INSERT INTO session VALUES(?, '', 1700000000000)`, sid)
		for j := range 4 {
			tx.Exec(`INSERT INTO message VALUES(?, ?, ?, '{}')`, fmt.Sprintf("m_%d_%d", i, j), sid, int64(1700000000000+j*1000))
		}
		key := "zcode:" + sid
		files[i] = file{agent: "zcode", key: key, path: p + "#" + sid, mod: modOf(ms(1700000000000)), more: &fileMore{sid: sid, oc: zcDB{ocDB{db}}}}
		want[key] = true
	}
	tx.Commit()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out := zcodeTitleStamps(files, want)
		if len(out) != n || out[0].size != 4 {
			b.Fatalf("unexpected out: len=%d size=%d", len(out), out[0].size)
		}
	}
}

func BenchmarkCursorEditorMessages(b *testing.B) {
	db, _ := openBenchSQLite(b, "cursor.db", `CREATE TABLE cursorDiskKV (key TEXT PRIMARY KEY, value BLOB);`)
	tx, _ := db.Begin()
	const n = 400
	var hdr strings.Builder
	hdr.WriteString(`{"createdAt":1700000000000,"lastUpdatedAt":1700000000000,"fullConversationHeadersOnly":[`)
	for i := range n {
		if i > 0 {
			hdr.WriteByte(',')
		}
		hid := fmt.Sprintf("b%04d", i)
		fmt.Fprintf(&hdr, `{"bubbleId":"%s","type":%d}`, hid, (i%2)+1)
		tx.Exec(`INSERT INTO cursorDiskKV VALUES(?, ?)`, "bubbleId:c1:"+hid, fmt.Sprintf(`{"type":%d,"text":"bubble text %d","createdAt":"2026-12-01T00:00:00Z"}`, (i%2)+1, i))
	}
	hdr.WriteString(`]}`)
	tx.Exec(`INSERT INTO cursorDiskKV VALUES('composerData:c1', ?)`, hdr.String())
	tx.Commit()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cnt := 0
		if err := editorMessages(db, "c1", func(string, string, time.Time) bool { cnt++; return true }); err != nil || cnt != n {
			b.Fatalf("cnt=%d err=%v", cnt, err)
		}
	}
}

func BenchmarkHermesFiles(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("USERPROFILE", home)
	b.Setenv("HERMES_HOME", filepath.Join(home, ".hermes"))
	dir := HermesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(hermesSchema); err != nil {
		b.Fatal(err)
	}
	tx, _ := db.Begin()
	const nSessions = 400
	for s := range nSessions {
		sid := fmt.Sprintf("sess-%04d", s)
		base := float64(1700000000 + s*100)
		tx.Exec(`INSERT INTO sessions(id,title,cwd,model,started_at,ended_at,last_activity_at,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,reasoning_tokens,api_call_count) VALUES(?,?,?,?,?,?,?,10,5,0,0,0,1)`,
			sid, "title", "/tmp", "m1", base, base+10, base+10)
		for m := range 20 {
			tx.Exec(`INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,?,?,?)`, sid, "user", "hello", base+float64(m))
		}
		for u := range 4 {
			tx.Exec(`INSERT INTO session_model_usage(session_id,model,billing_provider,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,reasoning_tokens,api_call_count,last_seen) VALUES(?,?,?,10,5,0,0,0,1,?)`,
				sid, fmt.Sprintf("m%d", u), "openai", base+float64(u*10))
		}
	}
	tx.Commit()
	db.Close()
	b.Cleanup(func() { closeDBs() })
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := hermesFiles()
		if len(got) != nSessions {
			b.Fatalf("got %d sessions, want %d", len(got), nSessions)
		}
	}
}

func BenchmarkCallFrameCodec(b *testing.B) {
	st := &callFile{Path: "/tmp/codex.jsonl", Agent: "codex", Size: 1 << 20, Mod: 1700000000, Off: 1 << 20, Session: "s1", Began: map[string]time.Time{}}
	for i := range 2000 {
		st.Calls = append(st.Calls, Call{
			ResponseID: fmt.Sprintf("resp_%d", i),
			Time:       time.Unix(1700000000+int64(i), 0).UTC(),
			Agent:      "codex",
			Session:    "s1",
			ThreadID:   "th1",
			Model:      "gpt-5.4",
			Tokens:     Tokens{Input: 1000 + i, Output: 100, CacheRead: 500, CacheWrite: 50},
			Reasoning:  20,
			Effort:     "high",
			Upstream:   "openai",
			Cwd:        "/work/repo",
			From:       int64(i * 100),
			To:         int64((i + 1) * 100),
			Msg:        fmt.Sprintf("msg_%d", i),
		})
	}
	var encoded bytes.Buffer
	if !encodeCalls(&encoded, st, 0) {
		b.Fatal("encodeCalls failed")
	}
	raw := encoded.Bytes()
	b.Run("encode", func(b *testing.B) {
		var buf bytes.Buffer
		b.SetBytes(int64(len(raw)))
		b.ReportAllocs()
		for range b.N {
			buf.Reset()
			if !encodeCalls(&buf, st, 0) {
				b.Fatal("encodeCalls failed")
			}
		}
	})
	b.Run("decode", func(b *testing.B) {
		payload := raw[8:]
		var f callFrame
		b.SetBytes(int64(len(payload)))
		b.ReportAllocs()
		for range b.N {
			f.Patches = f.Patches[:0]
			f.Strings = f.Strings[:0]
			if err := decodeFrame(payload, &f); err != nil {
				b.Fatal(err)
			}
		}
	})
}
