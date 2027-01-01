package gateway

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// A Responses client that asks for its answer in the background would come
// back for it to a gateway that keeps none: it is told so before any vendor
// starts on the work. One that has it streamed gets it as it comes.
func TestResponsesBackgroundIsRefused(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Responses, provider.Chat} {
		f := &fake{reply: okIn[proto]}
		speaking(t, proto, f)
		for _, path := range []string{"/v1/responses", "/responses"} {
			for _, stream := range []string{"", `,"stream":false`} {
				code, said := post(t, path, `{"model":"fake/m1","input":"hi","background":true`+stream+`}`)
				if msg := gjson.Get(said, "error.message").String(); code != 400 || !strings.Contains(msg, "background is not supported") {
					t.Errorf("%s on %s%s: %d %.300s", path, proto, stream, code, said)
				}
			}
		}
		if f.calls != 0 {
			t.Errorf("%s: the vendor was asked %d times", proto, f.calls)
		}
		for _, on := range []string{"true", "false", "null"} {
			if code, said := post(t, "/v1/responses", `{"model":"fake/m1","input":"hi","background":`+on+`,"stream":true}`); code != 200 || !strings.Contains(said, "ok") {
				t.Errorf("background %s, streamed, on %s: %d %.300s", on, proto, code, said)
			}
		}
	}
}
