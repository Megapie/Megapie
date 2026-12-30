package insights

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestWhileWaitingBeforeAnAttempt(t *testing.T) {
	ns := group([]provider.Provider{{ID: "second", Chat: "http://127.0.0.1:8897/v1"}})
	attach(ns, []gateway.Activity{{Active: gateway.Active{Provider: "second", Route: 57, Phase: "queue"}}}, nil)
	if ns[0].Waiting != 1 || ns[0].Running != 0 {
		t.Fatalf("a request waiting for its turn must leave the lane free: %+v", ns[0])
	}
}

func TestEndpointActivityAndPrivacy(t *testing.T) {
	ps := []provider.Provider{
		{ID: "one", Chat: "http://127.0.0.1:8896/v1/chat/completions?token=sensitive", Models: []string{"qwen"}, Key: "sensitive"},
		{ID: "alias", Responses: "http://127.0.0.1:8896/v1/responses", Models: []string{"another"}},
		{ID: "two", Anthropic: "http://[::1]:8897/v1/messages", Models: []string{"qwen"}},
		{ID: "cloud", Chat: "https://example.org/v1"},
		{ID: "forwarded", Chat: "http://10.0.0.1", Preset: provider.RemoteMagpiePreset},
	}
	ns := group(ps)
	if len(ns) != 3 || len(ns[0].Providers) != 2 || len(ns[0].Models) != 2 || ns[1].Host != "[::1]:8897" {
		t.Fatalf("instances %+v", ns)
	}
	attach(ns, []gateway.Activity{
		{Active: gateway.Active{Provider: "alias", Phase: "slot", Route: 51}},
		{Active: gateway.Active{Provider: "one", Phase: "upstream", Route: 52, Model: "group/pair"}, TargetModel: "qwen", CallerKeyName: "Alice", EstTok: 25, LiveMs: 1000},
		{Active: gateway.Active{Provider: "two", Phase: "rpm"}},
	}, map[string]gateway.Lane{"one": {Busy: 1, Limit: 2}})
	if ns[0].Waiting != 1 || ns[0].Running != 1 || ns[1].Waiting != 1 || ns[1].Running != 0 || ns[0].Active[1].Speed != 25 || ns[0].Active[1].Member != "Alice" || ns[0].Active[1].Model != "qwen" {
		t.Fatalf("load %+v", ns)
	}
	b, _ := json.Marshal(ns)
	if strings.Contains(string(b), "sensitive") {
		t.Fatal("provider secret disclosed")
	}
}

func TestAggregate(t *testing.T) {
	nodes := group([]provider.Provider{{ID: "one", Chat: "http://127.0.0.1:80/v1"}})
	now := time.Now()
	var rows []request
	for _, member := range []string{"a", "b", "a"} {
		x := summarize(usage.Record{Time: now, Agent: "codex", CallerKeyID: member, Session: "private-name", Provider: "one", Output: 4, Input: 12, Status: 200, Error: "sensitive", BodyIn: "very-private"}, func(usage.Record) (float64, bool) { return 0, false })
		rows = append(rows, x)
	}
	rows = append(rows, request{Provider: "one", Node: "10.1.0.2:80", At: now.UnixMilli()}, request{Provider: "cloud", At: now.UnixMilli()})
	out := aggregate(rows, nodes, []*member{{ID: "a"}}, url.Values{"view": {"sessions"}}, now)
	if len(out.Sessions) != 2 || out.Sessions[0].Calls != 2 || out.Members[0].Calls != 2 || out.Unknown != 3 || out.Failed != 3 || out.Output != 12 {
		t.Fatalf("usage %+v", out)
	}
	out = aggregate(rows, nodes, nil, url.Values{"session": {out.Sessions[0].ID}}, now)
	if len(out.Rows) != 2 || out.Rows[1].Key != "a" {
		t.Fatal("crossed member boundary")
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "private") || strings.Contains(string(b), "sensitive") {
		t.Fatal("disclosed session name or body")
	}
}

func isolated(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)

	if err := os.MkdirAll(filepath.Dir(provider.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestFiltersAndPages(t *testing.T) {
	now := time.Now()
	ns := group([]provider.Provider{{ID: "one", Chat: "http://localhost:9001/v1"}})
	rows := []request{
		{Provider: "one", Model: "q", Member: "Ada", At: now.UnixMilli(), MS: 100},
		{Provider: "one", Model: "b", At: now.UnixMilli(), MS: 5},
		{Provider: "one", Model: "q", Member: "Bob", At: now.Add(-48 * time.Hour).UnixMilli(), MS: 8},
	}
	query := url.Values{"period": {"3d"}, "model": {"q"}, "sort": {"ms"}, "dir": {"asc"}}
	out := aggregate(rows, ns, nil, query, now)
	if out.Count != 2 || len(out.Rows) != 2 || out.Rows[0].Member != "Bob" {
		t.Fatalf("filtered requests %+v", out.Rows)
	}
	query.Set("offset", "1")
	if out = aggregate(rows, ns, nil, query, now); len(out.Rows) != 1 || out.Rows[0].Member != "Ada" {
		t.Fatalf("next page %+v", out.Rows)
	}
}

func TestReprocessedContext(t *testing.T) {
	now := time.Now()
	ns := group([]provider.Provider{{ID: "p", Chat: "http://localhost:9002/v1"}})
	rows := []request{
		{At: now.UnixMilli(), Provider: "p", Model: "m", Session: "a", Input: 12000},
		{At: now.Add(-time.Minute).UnixMilli(), Provider: "p", Model: "m", Session: "b", Input: 11000},
		{At: now.Add(-2 * time.Minute).UnixMilli(), Provider: "p", Model: "m", Session: "a", Input: 10500},
	}
	markRedo(rows)
	q := url.Values{"redo": {"1"}}
	out := aggregate(rows, ns, nil, q, now)
	if out.Count != 1 || len(out.Rows) != 1 || out.Rows[0].At != now.UnixMilli() {
		t.Fatalf("reprocessed context filter %+v", out)
	}
}

func TestMemberShare(t *testing.T) {
	now := time.Date(2026, 5, 8, 12, 0, 0, 0, time.UTC)
	ns := group([]provider.Provider{{ID: "p", Chat: "http://localhost:9002/v1"}})
	value := 2.0
	rows := []request{
		{At: now.UnixMilli(), Provider: "p", Model: "m", Key: "one", Input: 300, Cost: &value},
		{At: now.Add(-time.Hour).UnixMilli(), Provider: "p", Model: "b", Key: "two", Input: 500, Cost: &value},
		{At: now.Add(-26 * time.Hour).UnixMilli(), Provider: "p", Model: "b", Key: "one", Input: 500, Cost: &value},
	}
	p := &member{ID: "one"}
	q := url.Values{"key": {"one"}, "period": {"today"}, "model": {"b", "m"}, "view": {"members"}}
	o := aggregate(rows, ns, []*member{p}, q, now)
	if o.ShareTotal != 4 || p.Cost != 2 || o.Calls != 1 || p.Days[12] != 2 || p.Days[13] != 2 || o.Bucket != "hour" || o.Points[12].By["m"] != [3]float64{2, 300, 1} {
		t.Fatalf("member cost %f, all %f, count %d, trend %+v", p.Cost, o.ShareTotal, o.Calls, p.Days)
	}
}

func TestSessionArchive(t *testing.T) {
	isolated(t)
	put(t, provider.Path(), `{"providers":[{"id":"one","name":"One","chat":"http://127.0.0.1:8896/v1/chat/completions","models":["m"],"contexts":{"m":262144}}]}`)
	save := func(on bool) {
		t.Helper()
		if err := settings.Save(settings.Settings{RequestArchiveLocal: on}); err != nil {
			t.Fatal(err)
		}
	}
	save(true)
	now := time.Now()
	ref := now.UTC().Format(time.DateOnly) + "/call-test"
	x := summarize(usage.Record{Time: now, Provider: "one", CallerKeyID: "a", Session: "private-thread", Agent: "test", Model: "m", RouteID: 42, Archive: ref, Status: 200}, func(usage.Record) (float64, bool) { return 0, false })
	s := Reader{history: &ledger{rows: []request{x}, next: now.Add(time.Hour)}}
	read := func(op string) string {
		t.Helper()
		path, q, _ := strings.Cut(op, "?")
		params, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		read := "usage:report"
		if path == "context" {
			read = "archive:read"
		}
		params.Add("endpoint", "http://127.0.0.1:8896")
		params.Add("metric", "timings.prompt_ms")
		params.Add("metric", "timings.draft_n_accepted")
		got, err := s.Read(t.Context(), nil, read, params, true)
		if err != nil {
			t.Fatal(err)
		}
		v, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	arch := gateway.Archived{ID: ref, Call: gateway.Call{From: provider.Chat, Route: 42},
		Request:  gateway.ArchivePart{Path: "/v1/chat?secret=secret-query", Headers: map[string][]string{"Authorization": {"secret-header"}, "X-Custom": {"custom-secret"}, "Content-Type": {"application/json"}}, Body: `{"stream":true,"model":"m","messages":[{"role":"system","content":"previous context"},{"role":"user","content":"step question"}]}`},
		Response: gateway.ArchivePart{Status: 200, Body: `{"timings":{"prompt_ms":325,"predicted_ms":1200,"draft_n":10,"draft_n_accepted":8},"choices":[{"message":{"role":"assistant","content":"step answer","tool_calls":[{"id":"1","type":"function","function":{"name":"lookup","arguments":"{\"password\":\"private-value\"}"}}]}}]}`}}
	name, _ := gateway.ArchiveName(now.UTC().Format(time.DateOnly), "call-test")
	data, err := json.Marshal(arch)
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.LocalArchive().Put(t.Context(), name, data); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"archive": {"1"}, "endpoint": {"http://127.0.0.1:8896"}, "view": {"requests"}, "metric": {"timings.prompt_ms"}}
	v, err := s.Read(t.Context(), nil, "usage:report", query, false)
	if err != nil {
		t.Fatal(err)
	}
	restricted := v.(report)
	if len(restricted.Rows) != 1 || restricted.ArchiveVersion != 0 || restricted.Rows[0].Step != "" || restricted.Rows[0].Numbers != nil {
		t.Fatalf("usage-only report read the archive")
	}
	query.Set("metric", "choices.0.message.content")
	if _, err := s.Read(t.Context(), nil, "usage:report", query, true); err == nil {
		t.Fatal("unbounded archive query accepted")
	}
	for _, read := range []string{"archive:read", "archive:search"} {
		if _, err := s.Read(t.Context(), nil, read, query, false); err == nil {
			t.Fatalf("undeclared %s", read)
		}
	}
	all := read("history?period=30d")
	list := read("history?period=30d&session=" + x.Session)
	if strings.Contains(all, `"step"`) || strings.Contains(all+list, ref) || strings.Contains(all+list, "private-thread") || strings.Contains(all+list, "step question") {
		t.Fatal("history revealed content or reference")
	}
	var d struct{ Rows []struct{ Step string } }
	if err := json.Unmarshal([]byte(list), &d); err != nil || len(d.Rows) != 1 || d.Rows[0].Step == "" {
		t.Fatalf("missing session step: %s", list)
	}
	op := "context?step=" + d.Rows[0].Step + "&session="
	content := read(op + x.Session)
	for _, want := range []string{"previous context", "step question", "step answer", "lookup"} {
		if !strings.Contains(content, want) {
			t.Errorf("missing %s: %s", want, content)
		}
	}
	if strings.Contains(content, "private-value") || strings.Contains(content, ref) {
		t.Fatal("context exposed a secret or archive path")
	}
	check := func(q, reason string) {
		t.Helper()
		if got := read(q); !strings.Contains(got, `"state":"`+reason+`"`) || strings.Contains(got, "step question") {
			t.Errorf("want %s, got %s", reason, got)
		}
	}
	find := func(id, word string, want bool) {
		t.Helper()
		v, err := s.Read(t.Context(), nil, "archive:search", url.Values{"endpoint": {"http://127.0.0.1:8896"}, "session": {id}, "query": {word}}, true)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), x.stepID()) != want || strings.Contains(string(b), "step answer") {
			t.Errorf("unexpected search response %s", b)
		}
	}
	find(x.Session, "STEP ANSWER", true)
	find(x.Session, "lookup", true)
	find(x.Session, "private-value", false)
	find("elsewhere", "step answer", false)
	raw := read(op + x.Session + "&mode=raw")
	for _, want := range []string{"step answer", "step question", "/v1/chat", "application/json"} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw missing %s", want)
		}
	}
	for _, secret := range []string{"private-value", ref, "secret-query", "secret-header", "custom-secret"} {
		if strings.Contains(raw, secret) {
			t.Errorf("raw exposed %s", secret)
		}
	}
	if got := read("history?view=sessions"); !strings.Contains(got, `"title":"step question"`) || strings.Contains(got, "step answer") {
		t.Error("session title missing or exposed reply")
	}
	if got := read("history?view=members"); !strings.Contains(got, `"removed":true`) {
		t.Error("historical member missing")
	}
	for _, want := range []string{`"window":262144`, `"kept":"archive"`, `"stream":true`, `"timings.prompt_ms":325`, `"timings.draft_n_accepted":8`} {
		if !strings.Contains(list, want) {
			t.Errorf("missing %s", want)
		}
	}
	check(op+"other&mode=raw", "missing")
	check(op+"other", "missing")
	check(op, "missing")
	s.history.rows[0].Session = ""
	one := read("history?period=30d&view=requests")
	var live report
	if err := json.Unmarshal([]byte(one), &live); err != nil || live.ArchiveVersion == 0 || len(live.Rows) != 1 || live.Rows[0].Step == "" {
		t.Fatalf("missing single request link: %s", one)
	}
	if strings.Contains(one, ref) || strings.Contains(one, "step question") || live.HasSessions {
		t.Fatal("request list revealed the archive or invented a session")
	}
	single := "context?step=" + live.Rows[0].Step
	if got := read(single); !strings.Contains(got, "step question") || !strings.Contains(got, "step answer") || strings.Contains(got, "private-value") {
		t.Fatalf("single request without a session: %s", got)
	}
	check(single+"&session=other", "missing")
	check("context", "missing")
	s.history.rows[0].Node = "other:9000"
	check(single, "missing")
	s.history.rows[0].Node = ""
	s.history.rows[0].ID++
	check(single, "missing")
	s.history.rows[0] = x
	save(false)
	find(x.Session, "step answer", false)
	check(single, "off")
	check(op+x.Session+"&mode=raw", "off")
	if got := read("history?view=requests&kept=1"); !strings.Contains(got, `"count":0`) {
		t.Error("disabled archive still shown")
	}
	if got := read("history?view=sessions"); strings.Contains(got, "step question") {
		t.Error("disabled archive exposed title")
	}
	check(op+x.Session, "off")
	save(true)
	if err := gateway.ClearLocalArchive(); err != nil {
		t.Fatal(err)
	}
	if read("history?period=30d&session="+x.Session) == list {
		t.Fatal("open views cannot detect cleared context")
	}
	check(op+x.Session, "missing")
	if got := read("history?view=requests&kept=1"); !strings.Contains(got, `"count":0`) {
		t.Error("cleared archive still listed")
	}
}

func TestStreamWithoutArchive(t *testing.T) {
	isolated(t)
	now := time.Now().UTC().Add(-time.Second)
	usage.AppendWith(usage.Record{Provider: "one", RouteID: 142, Time: now, Model: "q", Input: 200, Output: 10, Status: 200}, usage.Extra{RequestType: usage.RequestStream})
	s := Reader{}
	nodes := group([]provider.Provider{{ID: "one", Chat: "http://localhost:9001/v1"}})
	got, err := s.historyView(t.Context(), nodes, url.Values{"view": {"requests"}})
	if err != nil || len(got.Rows) != 1 || got.Rows[0].Stream == nil || !*got.Rows[0].Stream || got.Rows[0].Kept != "" {
		t.Errorf("missing stream mode without body archive: %v %v", err, got.Rows)
	}
}
