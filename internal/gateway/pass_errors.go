package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// errorShape is the family of error bodies an API answers with: Chat's and
// Responses' are OpenAI's {"error":{"message","type","code","param"}},
// Anthropic's {"type":"error","error":{"type","message"}}, Gemini's
// {"error":{"code","message","status"}}. 0 for one with none of its own.
func errorShape(proto provider.Protocol) int {
	switch proto {
	case provider.Chat, provider.Responses:
		return 1
	case provider.Anthropic:
		return 2
	case provider.Gemini:
		return 3
	}
	return 0
}

func readErrorBody(r io.Reader) ([]byte, error) {
	const maxErrorBody = 16 << 20
	b, err := io.ReadAll(io.LimitReader(r, maxErrorBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading the upstream error: %w", err)
	}
	if len(b) > maxErrorBody {
		return nil, fmt.Errorf("upstream error body exceeds %d bytes", maxErrorBody)
	}
	return b, nil
}

type upstreamRefusal struct {
	res  *http.Response
	body []byte
	err  error
}

func readRefusal(res *http.Response) upstreamRefusal {
	b, err := readErrorBody(res.Body)
	if err == nil && res.Request != nil {
		dsSentOf(res.Request.Context()).forgetGone(res.StatusCode, b)
	}
	return upstreamRefusal{res, b, err}
}

func (f upstreamRefusal) explain(p provider.Provider) (int, error) {
	status := http.StatusBadGateway
	if f.res != nil {
		status = f.res.StatusCode
	}
	if f.err != nil {
		return status, errors.New(nameOnce(p, p.MaskError(f.err.Error())))
	}
	return status, errors.New(p.MaskError(providerError(p, f.res.Status, f.body)))
}

func passError(w http.ResponseWriter, p provider.Provider, proto, upstream provider.Protocol, res *http.Response, u *Usage) (int, string) {
	return readRefusal(res).pass(w, p, proto, upstream, u)
}

func (f upstreamRefusal) pass(w http.ResponseWriter, p provider.Provider, proto, upstream provider.Protocol, u *Usage) (int, string) {
	res, b, err := f.res, f.body, f.err
	status := res.StatusCode
	copyErrorHeaders(w.Header(), res.Header)
	if err != nil {
		msg := nameOnce(p, p.MaskError(err.Error()))
		return writeError(w, proto, status, msg), msg
	}
	if h := holdOf(w); h != nil {
		if note, ok := policyRefusal(b); ok {
			h.refused, h.failMsg = true, note
		} else if status == http.StatusTooManyRequests {
			if h.checkQuota {
				h.quota = p.ExhaustedAccountQuota(status, res.Header, b, time.Now())
			}
		} else if status < 500 {
			h.retired = readError(b).modelRetired(status)
		}
	}
	words := provider.APIError(b, res.Status)
	u.ErrType = provider.ErrorType(b)
	b = clientErrorBody(&p, b)
	words = p.MaskError(words)
	if shape := errorShape(proto); shape != 0 && errorShape(upstream) == shape {
		if ct := res.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		} else if json.Valid(b) {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		w.Write(b)
		return status, nameOnce(p, words)
	}
	typ, msg := errorTypeFor(status), words
	var code, param any
	if e := topGet(b, "error"); e.IsObject() {
		if t := e.Get("type"); t.Type == gjson.String && t.String() != "" {
			typ = t.String()
		} else if t := e.Get("status"); t.Type == gjson.String && t.String() != "" {
			typ = t.String() // Gemini's name for it
		}
		if m := e.Get("message"); m.Type == gjson.String {
			msg = m.String()
		}
		if c := e.Get("code"); c.Exists() && c.Type != gjson.Null {
			code = json.RawMessage(c.Raw)
		}
		if pr := e.Get("param"); pr.Exists() && pr.Type != gjson.Null {
			param = json.RawMessage(pr.Raw)
		}
	}
	return writeErrorAs(w, proto, status, typ, msg, code, param), nameOnce(p, words)
}

func copyErrorHeaders(dst, src http.Header) {
	for k, vs := range src {
		if clientErrorHeader(strings.ToLower(k)) {
			dst[k] = vs
		}
	}
}

func clientErrorHeader(k string) bool {
	switch k {
	case "x-request-id", "request-id", "x-should-retry", "retry-after", "retry-after-ms", "ratelimit", "x-codex-active-limit", "x-codex-credits-unlimited":
		return true
	}
	for _, prefix := range []string{"x-codex-primary-", "x-codex-secondary-"} {
		if suffix, ok := strings.CutPrefix(k, prefix); ok {
			switch suffix {
			case "reset-at", "reset-after-seconds", "used-percent", "window-minutes":
				return true
			}
		}
	}
	return strings.HasPrefix(k, "ratelimit-") || strings.HasPrefix(k, "x-ratelimit-") || strings.HasPrefix(k, "anthropic-ratelimit-")
}

func frameErrorHeaders(h http.Header) map[string]string {
	out := make(map[string]string)
	for k, vs := range h {
		if name := strings.ToLower(k); clientErrorHeader(name) && len(vs) > 0 {
			out[name] = vs[0]
		}
	}
	return out
}

// Some Responses relays carry HTTP headers inside the error envelope.
func clientErrorBody(p *provider.Provider, body []byte) []byte {
	var edits []rawEdit
	filter := func(raw []byte, members []memberSpan) {
		for _, m := range members {
			if !keyIs(raw[m.k0:m.k1], "headers") {
				continue
			}
			h := raw[m.v0:m.v1]
			var fields map[string]json.RawMessage
			if json.Unmarshal(h, &fields) != nil {
				continue
			}
			changed := false
			for k := range fields {
				if !clientErrorHeader(strings.ToLower(k)) {
					delete(fields, k)
					changed = true
				}
			}
			if changed {
				safe, _ := json.Marshal(fields)
				edits = replaceValue(edits, body, h, string(safe))
			}
		}
	}
	raw, members, _ := topMembers(body)
	filter(raw, members)
	for _, m := range members {
		if keyIs(raw[m.k0:m.k1], "error") {
			e, fields, _ := topMembers(raw[m.v0:m.v1])
			filter(e, fields)
		}
	}
	return []byte(p.MaskError(string(spliceValues(body, edits))))
}
