package gateway

import (
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// What Google's own tools put into the prompt is counted apart from it, in
// toolUsePromptTokenCount: a page URL context read is charged as input, what
// Google Search found is not. The counts are Google's example of the one
// (https://aistudio.google.com/docs/url-context) and one a user had of the
// other (https://discuss.ai.google.dev/t/131137, gemini-3-flash-preview);
// in both the total is the sum of the four.
func TestGoogleToolTokensAreInput(t *testing.T) {
	const (
		read     = `"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"https://a.example/","urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}]}`
		searched = `"groundingMetadata":{"webSearchQueries":["the answer"],"groundingChunks":[{"web":{"uri":"https://a.example/","title":"A"}}]}`
		ofRead   = `{"promptTokenCount":27,"toolUsePromptTokenCount":10309,"thoughtsTokenCount":31,"candidatesTokenCount":45,"totalTokenCount":10412}`
		ofSearch = `{"promptTokenCount":78,"toolUsePromptTokenCount":5372,"thoughtsTokenCount":1621,"candidatesTokenCount":219,"totalTokenCount":7290}`
	)
	for _, ran := range []struct {
		name, shown, counts string
		in, out             int
		total               string // what the client is told it came to
	}{
		{"a page read", read, ofRead, 27 + 10309, 45 + 31, "10412"},
		{"a search", searched, ofSearch, 78, 219 + 1621, ""},
		// whose tokens they are can't be told
		{"a page read and a search", read + "," + searched, ofRead, 27 + 10309, 45 + 31, "10412"},
	} {
		for client, total := range map[provider.Protocol]string{provider.Gemini: "usageMetadata.totalTokenCount", provider.Chat: "usage.total_tokens"} {
			for _, stream := range []bool{false, true} {
				t.Run(ran.name+", "+string(client)+map[bool]string{true: " streamed", false: " whole"}[stream], func(t *testing.T) {
					serveVendor(t, provider.Gemini, []string{
						sseOf("", `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"It is 42."}]}}],"usageMetadata":`+ran.counts+`}`),
						sseOf("", `{"candidates":[{"index":0,"content":{"role":"model","parts":[]},`+ran.shown+`}]}`),
						sseOf("", `{"candidates":[{"index":0,"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":`+ran.counts+`}`),
					}, nil)
					ask := wholeAsks[client]
					if stream {
						ask = streamedAsk(client)
					}
					code, body := post(t, ask.path, ask.body)
					if code != 200 {
						t.Fatalf("%d: %s", code, body)
					}
					recs := usage.Load(time.Time{})
					if len(recs) != 1 || recs[0].Input != ran.in || recs[0].Output != ran.out {
						t.Errorf("Google counted %s; booked %+v, want %d in and %d out", ran.counts, recs, ran.in, ran.out)
					}
					if !stream && ran.total != "" && gjson.Get(body, total).String() != ran.total {
						t.Errorf("Google counted %s; the client is told %s", ran.counts, body)
					}
				})
			}
		}
	}
}
