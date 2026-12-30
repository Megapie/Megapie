package gateway

import (
	"encoding/json"
	"net/http"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// A relay can keep the original JSON through request fitting. The model
// is the vendor name to put on the wire, empty for a body already named.
type upstreamBody struct {
	data  []byte
	model string
}

func (b upstreamBody) name() string {
	if b.model != "" {
		return b.model
	}
	return topGet(b.data, "model").String()
}

func (b upstreamBody) bytes() []byte {
	if b.model == "" {
		return b.data
	}
	return rewriteModel(b.data, b.model)
}

// set returns the complete bytes for body signing, compression or a
// plugin. A plain relay can send the change directly and needs no copy.
func (b upstreamBody) set(req *http.Request, p provider.Provider) []byte {
	data := b.data
	if b.model != "" {
		var swap bodySplice
		data, swap = modelChange(data, b.model)
		if swap.now != "" && !p.SignsWithAccessKey() && !p.IsRemoteMagpie() && !provider.OpenCodeRequest(req) {
			provider.SetBody(req, data[:swap.at], []byte(swap.now), data[swap.at+swap.old:])
			return nil
		}
		data = swap.in(data)
	}
	provider.SetBody(req, data)
	return data
}

// modelChange locates the top-level model after the other request edits.
// The same change can be sent in parts or applied to a contiguous body.
func modelChange(body []byte, model string) ([]byte, bodySplice) {
	v := topView(body, "model")
	if v.Type == gjson.String && v.Str == model {
		return body, bodySplice{}
	}
	if v.Type != gjson.String || !at(body, v) || !jsonValid(body) {
		return withFields(body, map[string]any{"model": model}), bodySplice{}
	}
	name, _ := json.Marshal(model)
	return body, splice(body, v, name)
}
