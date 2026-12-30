package gateway

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

func TestCodexForwardsClientCatalog(t *testing.T) {
	reply := responsesSSE("ok")
	relay, native := &fake{t: t, reply: reply}, &fake{t: t, reply: reply}
	up := setup(t, provider.Responses, relay)
	chatgpt(t, native.ServeHTTP)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Responses: up.URL + "/v1", Models: []string{"m1", "private-model"}, CodexAsSent: true}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{
		"codex-0.162.0.json",
		"codex-0.162.1-tool-search.json",
		"codex-0.169.0-tool-search.json",
		"codex-0.169.0-lite-tool-search.json",
		"codex-0.169.0-model-catalog.json",
		"codex-0.169.0-v2-lite.json",
	} {
		b := fixture(t, file)
		if !bytes.Contains(b, []byte("Available model overrides")) && !bytes.Contains(b, []byte("<model_catalog>")) {
			t.Fatalf("missing catalog in %s", file)
		}
		check := func(t *testing.T, f *fake, status int, body string) {
			t.Helper()
			if status != 200 || !strings.Contains(body, "response.completed") {
				t.Fatalf("status %d: %.250s", status, body)
			}
			for _, field := range []string{"tools", "input"} {
				want := gjson.GetBytes(b, field).Raw
				if got := gjson.GetBytes(f.got, field).Raw; got != want {
					t.Errorf("%s changed from %d to %d bytes", field, len(want), len(got))
				}
			}
			if bytes.Contains(f.got, []byte("fake/private-model")) {
				t.Error("sent a local model to the upstream")
			}
		}
		t.Run(file+"/responses", func(t *testing.T) {
			status, body := postWith(t, "/v1/responses", string(rewriteModel(b, "fake/m1")), map[string]string{"User-Agent": "codex_cli_rs/0.169.0"})
			check(t, relay, status, body)
		})
		t.Run(file+"/backend", func(t *testing.T) {
			status, body := codexPost(t, string(rewriteModel(b, "gpt-6-sol")))
			check(t, native, status, body)
		})
	}
}

func TestCodexKeepsCodeModeDescription(t *testing.T) {
	f := &fake{t: t, reply: responsesSSE("ok")}
	up := setup(t, provider.Responses, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Responses: up.URL + "/v1", Models: []string{"m1", "m2", "private-model"}}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Code Mode fixture")
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"fake/m1", "fake/m2"}}); err != nil {
		t.Fatal(err)
	}
	head := map[string]string{
		"User-Agent":    "codex_cli_rs/0.166.0",
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + secrets[0],
	}
	const desc = "Discover deferred tools through ALL_TOOLS"
	const tool = `{"type":"custom","name":"exec","description":"` + desc + `","format":{"type":"text"}}`
	for _, tc := range []struct{ name, body string }{
		{"tools", `{"model":"fake/m1","input":"hello","tools":[` + tool + `],"stream":true}`},
		{"additional_tools", `{"model":"fake/m1","input":[{"role":"user","content":"hello"},{"type":"additional_tools","tools":[` + tool + `]}],"stream":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := postWith(t, "/v1/responses", tc.body, head)
			if code != 200 || !strings.Contains(body, "response.completed") {
				t.Fatalf("code %d: %.250s", code, body)
			}
			sameJSON(t, []byte(gjson.GetBytes(f.got, "tools").Raw), "["+tool+"]")
			if bytes.Contains(f.got, []byte("fake/m2")) || bytes.Contains(f.got, []byte("fake/private-model")) {
				t.Error("a local model was sent to the upstream")
			}
		})
	}
}
