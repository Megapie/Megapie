package gateway

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// webpShot is a 2x1 lossless webp, as Claude Desktop's browser tool
// answers a screenshot (#4732).
var webpShot = "UklGRh4AAABXRUJQVlA4TBEAAAAvAQAAAA+w//Mf8x8VMqL/AQA="

// zhipuFileRefusal is GLM's 400 [1214], its word for a content block it
// took for a file of its own and found no file_id, file_url or file_data
// in — what its Anthropic-style endpoint says of a webp picture (#4732).
const zhipuFileRefusal = `{"type":"error","error":{"type":"invalid_request_error","message":"[1214][messages[0].content[0].file必须传入file_id、file_url、file_data至少之一]"}}`

// zhipuFormatRefusal is GLM's 400 [1210] for an image it doesn't parse,
// the other of the reporter's two, the pair alternating (#4732).
const zhipuFormatRefusal = `{"error":{"code":"1210","message":"[1210][图片输入格式/解析错误]"}}`

func TestWebPRefusalKeepsOriginalMediaType(t *testing.T) {
	var mts []string
	f := &fake{t: t, reply: anthropicHi}
	f.refuse = func(b []byte) (int, string) {
		mt := gjson.GetBytes(b, "messages.0.content.0.source.media_type").String()
		mts = append(mts, mt)
		if mt == "image/webp" {
			return 400, zhipuFileRefusal
		}
		return 0, ""
	}
	setup(t, provider.Anthropic, f)
	srv := New()
	ask := `{"model":"m1","max_tokens":32,"messages":[{"role":"user","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/webp","data":"` + webpShot + `"}},` +
		`{"type":"text","text":"这是什么"}]}]}`
	for turn, want := range [][]string{{"image/webp"}, {"image/webp"}} {
		mts = nil
		code, body := postTo(t, srv, "/v1/messages", ask)
		if code != 400 || body != zhipuFileRefusal || len(mts) != len(want) {
			t.Fatalf("turn %d: %d %s, media types sent %q, want %q", turn+1, code, body, mts, want)
		}
		for i, mt := range want {
			if mts[i] != mt {
				t.Fatalf("turn %d: media type sent %d is %q, want %q (all %q)", turn+1, i, mts[i], mt, mts)
			}
		}
	}
}

func TestZhipuImageRefusalReturnsDirectly(t *testing.T) {
	plan := &fake{t: t, ctype: "application/json", code: 400, reply: zhipuFileRefusal}
	spare := &fake{t: t, ctype: "application/json", reply: `{"id":"from-spare","choices":[]}`}
	twoProviders(t, plan, spare)
	code, body := post(t, "/v1/chat/completions", chatReq)
	if code != 400 || body != zhipuFileRefusal || spare.calls != 0 {
		t.Fatalf("%d %s", code, body)
	}
	if plan.calls != 1 {
		t.Fatalf("plan asked %d times, want 1", plan.calls)
	}
}

func TestZhipuImageRefusalWords(t *testing.T) {
	// the message \u-escaped, as a relay may pass it on (#1669)
	escaped := `{"error":{"code":"1214","message":"[1214][messages[0].content[0].file\u5fc5\u987b\u4f20\u5165file_id\u3001file_url\u3001file_data\u81f3\u5c11\u4e4b\u4e00]"}}`
	for _, b := range []string{
		zhipuFileRefusal,
		zhipuFormatRefusal,
		escaped,
		`{"error":{"message":"messages: field required"}}`,
		`{"error":{"message":"messages[1210].content: must have a role"}}`,
		// Z.ai's other 1210, its word for a model that always thinks
		// (TestAnthropicPassthroughModelThatAlwaysThinks): the bare code,
		// without the double brackets or the picture's words, is none of
		// this family
		`{"type":"error","error":{"type":"1210","message":"GLM-5.3 always engages in thinking; use low, high, or max"}}`,
	} {
		checkErrorOutput(t, 400, []byte(b))
	}

}
