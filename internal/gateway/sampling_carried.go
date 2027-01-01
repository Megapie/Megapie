package gateway

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// sampled notes what the client asked at field (Request.Sampling). A
// penalty of 0 and a top_k of 0 or less ask nothing: many clients send
// them with every request.
func (r *Request) sampled(field string, v json.RawMessage) {
	n := gjson.ParseBytes(v)
	if n.Type != gjson.Number || field != "seed" && n.Num == 0 || field == "top_k" && n.Num < 0 {
		return
	}
	if r.Sampling == nil {
		r.Sampling = map[string]json.RawMessage{}
	}
	r.Sampling[field] = bytes.Clone(v)
}

// geminiSample is v, asked at field, as Gemini takes it. Its seed is an
// int32: a larger one, which Chat takes, goes as its low half, the same one
// each time.
func geminiSample(field string, v json.RawMessage) any {
	if field == "seed" {
		return int32(gjson.ParseBytes(v).Int())
	}
	return v
}
