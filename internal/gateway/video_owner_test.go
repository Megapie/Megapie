package gateway

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// ownedVideos plays the vendors' videos APIs as they keep a video: for the
// key or account that started it, and for no other.
type ownedVideos struct {
	*httptest.Server
	mu      sync.Mutex
	tried   []string // the keys a start came on
	by      string   // the key the video was started on
	asked   []string // the keys it was asked after on
	status  int      // how a refused key is answered
	refusal string
}

// newOwnedVideos says made of a video asked after, and answers the keys of
// refused, unless the test says otherwise, that they don't have the model.
func newOwnedVideos(t *testing.T, made string, refused ...string) *ownedVideos {
	t.Helper()
	v := &ownedVideos{status: 404, refusal: `{"error":{"code":"model_not_found","message":"The model does not exist or your account does not have access to it"}}`}
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/made.mp4" {
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "made-mp4-bytes")
			return
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			v.tried = append(v.tried, key)
		}
		switch {
		case slices.Contains(refused, key):
			w.WriteHeader(v.status)
			io.WriteString(w, v.refusal)
		case r.Method == "POST":
			v.by = key
			io.WriteString(w, `{"id":"task-1","request_id":"task-1","task_id":"task-1","output":{"task_id":"task-1","task_status":"PENDING"}}`)
		case key != v.by:
			v.asked = append(v.asked, key)
			w.WriteHeader(404)
			io.WriteString(w, `{"error":{"code":"not_found","message":"no such video"}}`)
		case strings.HasSuffix(r.URL.Path, "/content"):
			v.asked = append(v.asked, key)
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "made-mp4-bytes")
		default:
			v.asked = append(v.asked, key)
			io.WriteString(w, made)
		}
	}))
	t.Cleanup(v.Close)
	return v
}

const (
	arkMade    = `{"id":"task-1","model":"doubao-seedance-2.0-mini","status":"succeeded","content":{"video_url":"http://media.example.test/made.mp4"},"duration":5}`
	grokMade   = `{"status":"done","progress":100,"model":"grok-imagine-video","video":{"url":"http://media.example.test/made.mp4","duration":6}}`
	openAIMade = `{"id":"task-1","object":"video","status":"completed","progress":100,"model":"grok/grok-imagine-video"}`
	wanMade    = `{"request_id":"r","output":{"task_id":"task-1","task_status":"SUCCEEDED","video_url":"http://media.example.test/made.mp4"}}`
)

// arkAgentPlan is a Volcengine Agent Plan at Ark's own host, which v plays.
func arkAgentPlan(t *testing.T, v *ownedVideos, keys ...provider.KeyAccount) string {
	t.Helper()
	fresh(t)
	p, err := provider.FromPreset("volcengine")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALL_PROXY", v.URL)
	p.ID, p.Key, p.Keys = "ark-agent", "k1", keys
	p.Chat, p.Responses = "http://ark.cn-beijing.volces.com/api/plan/v3", "http://ark.cn-beijing.volces.com/api/plan/v3"
	p.Anthropic = "http://ark.cn-beijing.volces.com/api/plan"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return "ark-agent/doubao-seedance-2.0-mini"
}

// farMagpie is another MegaPie, which v plays, with keys.
func farMagpie(t *testing.T, v *ownedVideos, keys ...provider.KeyAccount) string {
	t.Helper()
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "far", Name: "Far", Preset: provider.RemoteMagpiePreset, Chat: v.URL + "/v1",
		Key: "k1", Keys: keys, Models: []string{"grok/grok-imagine-video"}}); err != nil {
		t.Fatal(err)
	}
	return "far/grok/grok-imagine-video"
}

// grokAccounts is a Grok subscription, which v plays, signed in to two
// accounts, k1's first.
func grokAccounts(t *testing.T, v *ownedVideos) string {
	t.Helper()
	grokSignedIn(t, v.Config.Handler)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "grok", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	return "grok/grok-imagine-video"
}

func videoDownloads(t *testing.T, v *ownedVideos) {
	t.Helper()
	useProxy(t, v.URL)
	answers(t, map[string][]string{"media.example.test": {"198.18.0.7"}})
	tun(t, v.Server)
}

// The key or account that started a video is the one it is asked after and
// downloaded on, whichever comes first now: the vendor keeps a video for
// the one that made it.
func TestVideoStaysOnWhatStartedIt(t *testing.T) {
	second := provider.KeyAccount{Name: "second", Key: "k2"}
	for _, c := range []struct {
		name  string
		made  string
		lacks []string
		add   func(*testing.T, *ownedVideos) string
		by    string
	}{
		{"an Agent Plan's key", arkMade, nil, func(t *testing.T, v *ownedVideos) string { return arkAgentPlan(t, v) }, "k1"},
		{"an Agent Plan's second key", arkMade, []string{"k1"}, func(t *testing.T, v *ownedVideos) string { return arkAgentPlan(t, v, second) }, "k2"},
		{"a Grok subscription's second account", grokMade, []string{"k1"}, grokAccounts, "k2"},
		{"another MegaPie's second key", openAIMade, []string{"k1"}, func(t *testing.T, v *ownedVideos) string { return farMagpie(t, v, second) }, "k2"},
		{"a Token Plan's key on the Anthropic API", wanMade, []string{"k1"}, func(t *testing.T, v *ownedVideos) string {
			fresh(t)
			p, err := provider.FromPreset("qwencloud-token-plan")
			if err != nil {
				t.Fatal(err)
			}
			p.ID, p.Key, p.Keys = "qwen", "k1", []provider.KeyAccount{{Name: "second", Key: "k2", Protocol: provider.Anthropic}}
			p.Chat, p.Anthropic = v.URL+"/compatible-mode/v1", v.URL+"/apps/anthropic"
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			return "qwen/wan3.0-video"
		}, "k2"},
		{"an Agent Plan key beside a Coding Plan's, at a host of the user's", arkMade, nil, func(t *testing.T, v *ownedVideos) string {
			fresh(t)
			if err := provider.Save(provider.Provider{ID: "volc", Name: "Volc", Preset: "volcengine",
				Chat: v.URL + "/api/coding/v3", Responses: v.URL + "/api/coding/v3", Anthropic: v.URL + "/api/coding",
				Key: "k1", Keys: []provider.KeyAccount{{Name: "Agent", Key: "k2", Plan: "agent"}}}); err != nil {
				t.Fatal(err)
			}
			return "volc/doubao-seedance-2.0-mini"
		}, "k2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newOwnedVideos(t, c.made, c.lacks...)
			model := c.add(t, v)
			videoDownloads(t, v)
			s := New()
			pin := ""
			if len(c.lacks) > 0 {
				pin = provider.KeyID(c.by)
				if strings.HasPrefix(model, "grok/") {
					pin = mustFind(t, "grok").AlsoOn()[0].Account.User
				}
			}
			code, obj, raw, _ := request(t, s, "POST", "/v1/videos", "application/json", `{"model":"`+model+`","prompt":"a kite","seconds":"5"}`, pin)
			id, _ := obj["id"].(string)
			if code != 200 || id == "" {
				t.Fatalf("start: %d %s", code, raw)
			}
			if code, obj, raw, _ = request(t, s, "GET", "/v1/videos/"+id, "", ""); code != 200 || obj["status"] != "completed" {
				t.Errorf("poll: %d %s", code, raw)
			}
			if code, _, raw, _ = request(t, s, "GET", "/v1/videos/"+id+"/content", "", ""); code != 200 || string(raw) != "made-mp4-bytes" {
				t.Errorf("content: %d %s", code, raw)
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			if !slices.Equal(v.tried, []string{c.by}) || v.by != c.by || slices.ContainsFunc(v.asked, func(k string) bool { return k != c.by }) {
				t.Errorf("started on %s, asked after on %v; want %s", v.by, v.asked, c.by)
			}
		})
	}
}

// Ids already handed out carry other marks: an account's with an "a" before
// it, and "0" for a key of an Agent Plan or another MegaPie, which names the
// key only while one is on.
func TestVideoIDsHandedOutBefore(t *testing.T) {
	old := func(p provider.Provider, theirs, by string) string {
		return "video_" + p.ID + "." + theirs + "." + strconv.FormatInt(time.Now().Unix(), 10) + "." + by
	}
	far := base64.RawURLEncoding.EncodeToString([]byte("task-1"))
	second := provider.KeyAccount{Name: "second", Key: "k2"}
	for _, c := range []struct {
		name string
		made string
		add  func(*testing.T, *ownedVideos) string
		id   func(t *testing.T) string
		by   string // "" for an id that can't be told
	}{
		{"an account's", grokMade, grokAccounts, func(t *testing.T) string {
			p := mustFind(t, "grok")
			return old(p, "task-1", "a"+signer(p.AlsoOn()[0]))
		}, "k2"},
		{"the only key's of an Agent Plan", arkMade, func(t *testing.T, v *ownedVideos) string { return arkAgentPlan(t, v) }, func(t *testing.T) string {
			return old(mustFind(t, "ark-agent"), "task-1", "0")
		}, "k1"},
		{"the only key's of another MegaPie", openAIMade, func(t *testing.T, v *ownedVideos) string { return farMagpie(t, v) }, func(t *testing.T) string {
			return old(mustFind(t, "far"), far, "0")
		}, "k1"},
		{"one of two keys' of another MegaPie", openAIMade, func(t *testing.T, v *ownedVideos) string { return farMagpie(t, v, second) }, func(t *testing.T) string {
			return old(mustFind(t, "far"), far, "0")
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newOwnedVideos(t, c.made)
			c.add(t, v)
			videoDownloads(t, v)
			v.by = c.by
			s, id := New(), c.id(t)
			for _, suffix := range []string{"", "/content"} {
				code, obj, raw, _ := request(t, s, "GET", "/v1/videos/"+id+suffix, "", "")
				if c.by != "" {
					if code != 200 {
						t.Errorf("%q: %d %s", suffix, code, raw)
					}
				} else if code != 404 || !strings.Contains(errorOf(obj), "doesn't say which key of Far started it") {
					t.Errorf("%q: %d %s", suffix, code, raw)
				}
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			if slices.ContainsFunc(v.asked, func(k string) bool { return k != c.by }) {
				t.Errorf("asked after on %v, want %q", v.asked, c.by)
			}
		})
	}
}

// A gateway key held to some accounts asks after a video only where it may
// use the account that made it: another it may use doesn't have it.
func TestVideoOfAnAccountTheKeyMayNotUse(t *testing.T) {
	v := newOwnedVideos(t, grokMade, "k1")
	model := grokAccounts(t, v)
	videoDownloads(t, v)
	p := mustFind(t, "grok")
	keys, secrets := newCaller(t, "First", "Second")
	for i, q := range []provider.Provider{p, p.AlsoOn()[0]} {
		if _, err := access.Update("accounts-key", access.Change{Key: keys[i].ID, Accounts: []string{"grok/" + q.AccountID()}}); err != nil {
			t.Fatal(err)
		}
	}
	h := New().Handler()
	code, obj, raw := asKey(t, h, secrets[1], "POST", "/v1/videos", `{"model":"`+model+`","prompt":"a kite"}`)
	id, _ := obj["id"].(string)
	if code != 200 || id == "" {
		t.Fatalf("start: %d %s", code, raw)
	}
	for _, path := range []string{"/v1/videos/" + id, "/v1/videos/" + id + "/content"} {
		if code, _, raw = asKey(t, h, secrets[1], "GET", path, ""); code != 200 {
			t.Errorf("the key that may use the account, %s: %d %s", path, code, raw)
		}
		if code, obj, raw = asKey(t, h, secrets[0], "GET", path, ""); code != 403 || !strings.Contains(errorOf(obj), "not allowed to use the accounts") {
			t.Errorf("the key that may not, %s: %d %s", path, code, raw)
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if slices.Contains(v.asked, "k1") {
		t.Errorf("asked after on %v", v.asked)
	}
}
