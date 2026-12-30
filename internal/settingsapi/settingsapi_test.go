package settingsapi

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// home gives the test a home of its own, with no settings.json yet.
func home(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	testenv.SetHome(t, root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, ".config"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
}

// sample is a value of t that isn't was, as JSON carries it.
func sample(t reflect.Type, key string, was reflect.Value) reflect.Value {
	v := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Bool:
		v.SetBool(!was.Bool())
	case reflect.String:
		s := "x"
		switch key {
		case "searcher", "searcherThen":
			s = "off" // a model is checked against the catalog
		}
		for _, c := range Choices[key] {
			if c != was.String() {
				s = c
				break
			}
		}
		v.SetString(s)
	case reflect.Int, reflect.Int64, reflect.Int32:
		v.SetInt(was.Int() + 7)
	case reflect.Float64, reflect.Float32:
		v.SetFloat(was.Float() + 1.5)
	case reflect.Pointer:
		elem := reflect.Zero(t.Elem())
		if !was.IsNil() {
			elem = was.Elem()
		}
		v.Set(reflect.New(t.Elem()))
		v.Elem().Set(sample(t.Elem(), key, elem))
	case reflect.Slice:
		el := sample(t.Elem(), key, reflect.Zero(t.Elem()))
		v.Set(reflect.Append(reflect.MakeSlice(t, 0, 1), el))
	case reflect.Map:
		v.Set(reflect.MakeMap(t))
		v.SetMapIndex(sample(t.Key(), "", reflect.Zero(t.Key())), sample(t.Elem(), "", reflect.Zero(t.Elem())))
	case reflect.Struct:
		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() {
				v.Field(i).Set(sample(f.Type, "", reflect.Zero(f.Type)))
			}
		}
	}
	return v
}

// Keys are the fields POST /api/settings saves from what it's sent, no
// more and no fewer: each field of settings.Settings is sent changed, on
// its own, and the ones the save takes are compared with Keys. A field
// added to Settings that the save takes (or carries) without Keys knowing
// fails here, and so `magpie settings` can't fall behind the window
// (#4745).
func TestKeysAreWhatTheSaveWrites(t *testing.T) {
	home(t)
	videoModel(t)
	cur := settings.Defaults()
	curJSON, err := json.Marshal(cur)
	if err != nil {
		t.Fatal(err)
	}
	st := reflect.TypeFor[settings.Settings]()
	var written []string
	for i := range st.NumField() {
		f := st.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if key == "" || key == "-" {
			continue
		}
		was := reflect.ValueOf(cur).Field(i)
		val := sample(f.Type, key, was)
		b, err := json.Marshal(val.Interface())
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(curJSON, &m)
		m[key] = b
		body, _ := json.Marshal(m)
		in, err := Merge(body, cur, false)
		if err != nil {
			t.Fatalf("%s sent as %s: %v", key, b, err)
		}
		if !reflect.DeepEqual(reflect.ValueOf(in).Field(i).Interface(), was.Interface()) {
			written = append(written, key)
		}
	}
	// settings.Save keeps the file's own: the page can send it, and it
	// is never written by this save (SetSessionReads writes it)
	written = slices.DeleteFunc(written, func(k string) bool { return k == "sessionReads" })
	got, want := slices.Sorted(slices.Values(written)), slices.Sorted(slices.Values(Keys))
	if !slices.Equal(got, want) {
		t.Errorf("the save writes keys Keys doesn't name, or Keys names keys it doesn't write:\n only saved: %v\n only in Keys: %v",
			minus(got, want), minus(want, got))
	}
	for _, k := range Keys {
		if _, ok := Field(k); !ok {
			t.Errorf("Keys names %q, which settings.Settings doesn't have", k)
		}
	}
	if len(Keys) != len(slices.Compact(slices.Sorted(slices.Values(Keys)))) {
		t.Error("Keys names a key twice")
	}
}

// videoModel sets up a provider whose clip-1 the user marked a video
// model (#1399), so studio/clip-1 is one videoGen can name.
func videoModel(t *testing.T) {
	t.Helper()
	if err := provider.Save(provider.Provider{ID: "studio", Name: "Studio", Chat: "https://studio.example/v1", Key: "sk-studio", Models: []string{"chat-1", "clip-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := providertest.SetModelKind("studio/clip-1", provider.KindVideo); err != nil {
		t.Fatal(err)
	}
}

func minus(a, b []string) []string {
	var out []string
	for _, k := range a {
		if !slices.Contains(b, k) {
			out = append(out, k)
		}
	}
	return out
}

// Setting one key through Body leaves every other the user set as it
// is, and a key the save keeps when it isn't sent is set even to its
// zero value.
func TestBodySetsOneKeyOnly(t *testing.T) {
	home(t)
	s := settings.Defaults()
	s.Theme, s.NoBird, s.ReduceMotion, s.Currency, s.Proxy = "dark", true, true, "cny", "http://127.0.0.1:7890"
	two := 2
	s.RefusalRetries = &two
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	set := func(key, value string) settings.Settings {
		t.Helper()
		cur, err := settings.LoadChecked()
		if err != nil {
			t.Fatal(err)
		}
		body, err := Body(cur, key, json.RawMessage(value))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := Apply(body, false); err != nil {
			t.Fatalf("%s=%s: %v", key, value, err)
		}
		return settings.Load()
	}
	got := set("noBird", "false")
	if got.NoBird {
		t.Error("noBird set to false stayed on: a zero value was read as not sent")
	}
	got = set("lang", `"zh"`)
	if got.Lang != "zh" || got.Theme != "dark" || !got.ReduceMotion || got.Currency != "cny" ||
		got.Proxy != "http://127.0.0.1:7890" || got.RefusalRetries == nil || *got.RefusalRetries != 2 {
		t.Errorf("setting lang changed what the user set: %+v", got)
	}
}

// A value the save refuses writes nothing, whichever way it came in.
func TestRefusedValueWritesNothing(t *testing.T) {
	home(t)
	s := settings.Defaults()
	s.Theme = "dark"
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"theme":             `"neon"`,
		"lang":              `"xx"`,
		"currency":          `"provider"`,
		"trayUsageEvery":    `3`,
		"trayAnthropicMark": `true`,
		"trayCurrency":      `"cny"`,
		"totalCurrency":     `"cny"`,
		"quotaEvery":        `5`,
		"timeZone":          `"Asia/Shanghai"`,
		"inUncached":        `true`,
		"usageAlert":        `101`,
		"updateChannel":     `"nightly"`,
		"updateSource":      `"cloudflare"`,
		"whatsNew":          `"always"`,
	} {
		cur := settings.Load()
		body, err := Body(cur, key, json.RawMessage(value))
		switch key {
		case "usageAlert", "updateChannel", "updateSource", "whatsNew",
			"trayUsageEvery", "trayAnthropicMark", "trayCurrency", "totalCurrency", "quotaEvery", "timeZone", "inUncached":
			if err == nil {
				t.Errorf("Body accepted retired setting %s", key)
			}
		default:
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := Apply(body, false); err == nil {
				t.Errorf("%s=%s was saved", key, value)
			}
		}
		after, _ := os.ReadFile(settings.Path())
		if !bytes.Equal(before, after) {
			t.Fatalf("%s=%s was refused but settings.json changed", key, value)
		}
	}
	if _, err := Body(settings.Load(), "port", json.RawMessage(`1`)); err == nil {
		t.Error("Body took port, which has a route of its own")
	}
}

// "Don't ask again" on the Quit question (zhujiu on Discord) holds across
// a save from a page that doesn't send quitNoAsk (the tray panel, or a
// page from before it), and Settings › General's Ask before quitting
// sending it false turns the question back on.
func TestQuitNoAskKeptUnlessSent(t *testing.T) {
	cur := settings.Defaults()
	cur.QuitNoAsk = true
	in, err := Merge([]byte(`{"theme":"dark"}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if !in.QuitNoAsk {
		t.Error("a save that didn't send quitNoAsk turned the Quit question back on")
	}
	in, err = Merge([]byte(`{"theme":"dark","quitNoAsk":false}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if in.QuitNoAsk {
		t.Error("quitNoAsk sent false left the Quit question off")
	}
}

func TestReplyModelSaves(t *testing.T) {
	for _, c := range []struct {
		name string
		cur  string // replyModel saved now
		body string
		want string // replyModel saved, "" the model asked for
	}{
		{"page picks vendor", settings.ReplyMember, `{"replyModel":"vendor","memberModel":true}`, settings.ReplyVendor},
		{"page picks asked", settings.ReplyMember, `{"replyModel":""}`, ""},
		{"page picks member", "", `{"replyModel":"member"}`, settings.ReplyMember},
		{"old page, vendor kept", settings.ReplyVendor, `{"memberModel":false}`, settings.ReplyVendor},
		{"ignore legacy enable", settings.ReplyVendor, `{"memberModel":true}`, settings.ReplyVendor},
		{"ignore legacy disable", settings.ReplyMember, `{"memberModel":false}`, settings.ReplyMember},
		{"old page, member kept", settings.ReplyMember, `{"memberModel":true}`, settings.ReplyMember},
		{"another page's save", settings.ReplyVendor, `{"theme":"dark"}`, settings.ReplyVendor},
	} {
		t.Run(c.name, func(t *testing.T) {
			home(t)
			if err := settings.Save(settings.Settings{ReplyModel: c.cur}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Apply([]byte(c.body), false); err != nil {
				t.Fatal(err)
			}
			if got := settings.Load().ReplyModel; got != c.want {
				t.Errorf("replyModel %q, want %q", got, c.want)
			}
		})
	}
	t.Run("reset", func(t *testing.T) {
		home(t)
		if err := settings.Save(settings.Settings{ReplyModel: settings.ReplyMember}); err != nil {
			t.Fatal(err)
		}
		cur := settings.Load()
		body, err := Body(cur, "replyModel", json.RawMessage(`""`))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := Apply(body, false); err != nil {
			t.Fatal(err)
		}
		if got := settings.Load().ReplyModel; got != "" {
			t.Errorf("reset left replyModel %q", got)
		}
	})
}

// Concise output is drawn by the gateway's settings script, not the core
// page. A save from a page or script that doesn't send the switch leaves it
// as it is rather than resetting it to off (#8530).
func TestConciseOutputSurvivesASaveThatDoesNotSendIt(t *testing.T) {
	home(t)
	videoModel(t)
	cur := settings.Load()
	cur.ConciseOutput = true
	if err := settings.Save(cur); err != nil {
		t.Fatal(err)
	}
	in, _, err := Apply([]byte(`{"theme":"light"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if !in.ConciseOutput || !settings.Load().ConciseOutput {
		t.Error("a theme save reset conciseOutput to off")
	}
}

// How long and how much recorded gateway conversations are kept
// (wangdepan on X): a save that doesn't send them (another row of
// Settings, the tray panel, a page from before them) keeps what the user
// set, and one that sends them sets them, for ever (-1) too.
func TestCardHideKeptUnlessSent(t *testing.T) {
	cur := settings.Defaults()
	cur.CardHide = []string{"pace", "whole"}
	in, err := Merge([]byte(`{"theme":"dark"}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(in.CardHide, cur.CardHide) {
		t.Errorf("a save that didn't send cardHide: %v", in.CardHide)
	}
	in, err = Merge([]byte(`{"theme":"dark","cardHide":[]}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.CardHide) != 0 {
		t.Errorf("cardHide sent empty: %v", in.CardHide)
	}
}

// The Usage cards' columns (VIDDsys39 on X): a save that doesn't send
// cardColumns keeps the number, and one that sends 0 is Automatic again.
func TestCardColumnsKeptUnlessSent(t *testing.T) {
	cur := settings.Defaults()
	cur.CardColumns = 3
	for body, want := range map[string]int{`{"theme":"dark"}`: 3, `{"theme":"dark","cardColumns":0}`: 0, `{"theme":"dark","cardColumns":2}`: 2} {
		in, err := Merge([]byte(body), cur, false)
		if err != nil {
			t.Fatal(err)
		}
		if in.CardColumns != want {
			t.Errorf("%s: %d columns, want %d", body, in.CardColumns, want)
		}
	}
}

// When to show what's new (humorce on Discord) and the switch it took the
// place of, which a magpie from before it reads: whichever a save changes
// decides, and the other follows it, from the window as from the CLI
// (Body, which sends the rest as it is). A value outside its three is
// refused in TestRefusedValueWritesNothing.
func TestSkillCheckOffKeptUnlessSent(t *testing.T) {
	cur := settings.Defaults()
	cur.SkillCheckOff = true
	in, err := Merge([]byte(`{"theme":"dark"}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if !in.SkillCheckOff {
		t.Error("a save that didn't send skillCheckOff turned the check back on")
	}
	in, err = Merge([]byte(`{"theme":"dark","skillCheckOff":false}`), cur, false)
	if err != nil {
		t.Fatal(err)
	}
	if in.SkillCheckOff {
		t.Error("skillCheckOff sent false left the check off")
	}
	if settings.Defaults().SkillCheckOff {
		t.Error("off by default")
	}
}

func TestDirectContextPreference(t *testing.T) {
	cur := settings.Defaults()
	for _, step := range []struct {
		body string
		on   bool
	}{
		{`{"theme":"light"}`, false},
		{`{"theme":"light","directContext":true}`, true},
		{`{"theme":"dark"}`, true},
		{`{"theme":"dark","directContext":false}`, false},
	} {
		next, err := Merge([]byte(step.body), cur, false)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := Value(next, "directContext")
		if !ok || got != step.on || next.RequestArchiveLocal {
			t.Fatalf("after %s, directContext=%v, archive=%t", step.body, got, next.RequestArchiveLocal)
		}
		cur = next
	}
}
