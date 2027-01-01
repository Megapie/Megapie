package gateway

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// An id longer than a float holds reaches the model and the client as it was
// written: in a call's arguments, given as an object or as text, in a
// function's result, in a tool's schema and in the call the model makes.
func TestInteractionsNumbersAsWritten(t *testing.T) {
	const id = "1234567890123456789"
	const reply = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"id":"c3","name":"ban","args":{"user_id":` + id + `}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`
	for _, stream := range []bool{false, true} {
		f := &fake{ctype: "application/json", reply: reply}
		if stream {
			f = &fake{reply: sse("data: " + reply)}
		}
		speaking(t, provider.Gemini, f)
		code, said := post(t, "/v1beta/interactions", fmt.Sprintf(`{"model":"fake/gemini-3.8-flash","store":false,"stream":%v,"input":[
			{"type":"user_input","content":[{"type":"text","text":"ban the last spammer"}]},
			{"type":"function_call","id":"c1","name":"last","arguments":{"guild":%[2]s}},
			{"type":"function_call","id":"c2","name":"last","arguments":"{\"guild\":%[2]s}"},
			{"type":"function_result","call_id":"c1","name":"last","result":{"user_id":%[2]s}},
			{"type":"function_result","call_id":"c2","name":"last","result":"none"}],
			"tools":[{"type":"function","name":"ban","parameters":{"type":"object","properties":{"user_id":{"type":"integer","maximum":%[2]s}}}}]}`, stream, id))
		if code != 200 || !strings.Contains(said, id) {
			t.Errorf("stream %v: the client got %d %.400s", stream, code, said)
		}
		for _, at := range []string{"contents.1.parts.0.functionCall.args.guild", "contents.1.parts.1.functionCall.args.guild",
			"contents.2.parts.0.functionResponse.response.user_id", "tools.0.functionDeclarations.0.parametersJsonSchema.properties.user_id.maximum"} {
			if got := gjson.GetBytes(f.got, at).Raw; got != id {
				t.Errorf("stream %v: %s went as %s in %s", stream, at, got, f.got)
			}
		}
	}
}
