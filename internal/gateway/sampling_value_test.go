package gateway

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// outOfRangeTemperature is #9114's refusal, word for word: a vendor
// naming the value it turned away before the field, with no
// unsupported_value code.
const outOfRangeTemperature = `{"error":{"message":"'1.5' is not supported for 'temperature' on this model. Supported range: 0 to 1.","type":"invalid_request_error"}}`

// #9114 (ManTouMT): a model that takes temperature in [0, 1] turned 1.5
// away as a value. The 1.5 request goes back to the client as the 400 it
// was, and the next request's valid 0.5 still reaches the model, on
// every API the client can speak.
func TestOutOfRangeTemperatureNotRemembered(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		for _, path := range []string{"", "/v1/messages"} {
			t.Run(fmt.Sprintf("%s%s", proto, path), func(t *testing.T) {
				f := &fake{t: t, reply: optionalFieldReply(proto)}
				f.refuse = func(b []byte) (int, string) {
					var v struct{ Temperature *float64 }
					json.Unmarshal(b, &v)
					if v.Temperature != nil && *v.Temperature > 1 {
						return 400, outOfRangeTemperature
					}
					return 0, ""
				}
				setup(t, proto, f)
				srv := New()
				ask, body := optionalFieldAsk(proto)
				if path != "" {
					ask, body = path, `{"model":"m1","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
				}
				for turn, temp := range []float64{0.5, 1.5, 0.5} {
					calls := f.calls
					code, reply := postTo(t, srv, ask, string(withFields([]byte(body), map[string]any{"temperature": temp})))
					wantCode := 200
					if temp > 1 {
						wantCode = 400
					}
					if code != wantCode || f.calls-calls != 1 {
						t.Fatalf("turn %d (temperature %v): %d after %d calls, want %d after 1: %s", turn+1, temp, code, f.calls-calls, wantCode, reply)
					}
					var sent struct{ Temperature *float64 }
					json.Unmarshal(f.got, &sent)
					if sent.Temperature == nil || *sent.Temperature != temp {
						t.Errorf("turn %d: temperature %v not sent as asked: %s", turn+1, temp, f.got)
					}
				}
			})
		}
	}
}
