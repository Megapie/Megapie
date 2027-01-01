package gateway

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestOptionalFieldValueErrorNotRetried(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		for _, tt := range []struct {
			name, field, invalid, valid, reply string
			status                             int
		}{
			{"metadata-type", "metadata", `"invalid"`, `{"session":"synthetic"}`, `{"error":{"message":"Invalid value for \"metadata\": expected an object","type":"invalid_request_error"}}`, 400},
			{"metadata-dict", "metadata", `"invalid"`, `{"session":"synthetic"}`, `{"message":{"detail":[{"type":"dict_type","loc":["body","metadata"],"msg":"Input should be a valid dictionary","input":"invalid"}]}}`, 422},
			{"metadata-dict-status-prefix", "metadata", `"Unknown name 'metadata': Cannot find field."`, `{"session":"synthetic"}`, `[400] {"detail":[{"type":"dict_type","loc":["body","metadata"],"msg":"Input should be a valid dictionary","input":"Unknown name 'metadata': Cannot find field."}]}`, 400},
			{"metadata-dict-litellm", "metadata", `"invalid"`, `{"session":"synthetic"}`, optionalFieldProxyFault("litellm", `{"detail":[{"type":"dict_type","loc":["body","metadata"],"msg":"Input should be a valid dictionary","input":"invalid"}]}`), 400},
			{"metadata-dict-openrouter", "metadata", `"invalid"`, `{"session":"synthetic"}`, optionalFieldProxyFault("openrouter", `{"detail":[{"type":"dict_type","loc":["body","metadata"],"msg":"Input should be a valid dictionary","input":"invalid"}]}`), 400},
			{"tier-value", "service_tier", `"priority"`, `"default"`, `{"error":{"message":"Unsupported value: 'service_tier' does not support 'priority' with this model.","param":"service_tier","code":"unsupported_value"}}`, 400},
		} {
			t.Run(string(proto)+"/"+tt.name, func(t *testing.T) {
				f := &fake{t: t, reply: optionalFieldReply(proto)}
				f.refuse = func(b []byte) (int, string) {
					var v map[string]json.RawMessage
					json.Unmarshal(b, &v)
					if string(v[tt.field]) == tt.invalid {
						return tt.status, tt.reply
					}
					return 0, ""
				}
				setup(t, proto, f)
				srv := New()
				path, body := optionalFieldAsk(proto)
				code, reply := postTo(t, srv, path, string(withFields([]byte(body), map[string]any{tt.field: json.RawMessage(tt.invalid)})))
				if code != tt.status || f.calls != 1 {
					t.Errorf("invalid value: %d after %d calls, want %d after one: %s", code, f.calls, tt.status, reply)
				}
				calls := f.calls
				code, reply = postTo(t, srv, path, string(withFields([]byte(body), map[string]any{tt.field: json.RawMessage(tt.valid)})))
				if code != 200 || f.calls-calls != 1 {
					t.Fatalf("valid value: %d after %d calls: %s", code, f.calls-calls, reply)
				}
				var sent map[string]json.RawMessage
				json.Unmarshal(f.got, &sent)
				if string(sent[tt.field]) != tt.valid {
					t.Errorf("valid %s lost after the value error: %s", tt.field, f.got)
				}
			})
		}
	}
}

func TestUnsupportedStoreIsReported(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		for _, tt := range []struct {
			name, reply string
			status      int
		}{
			{"mistral", `{"message":{"detail":[{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}]}}`, 422},
			{"mistral-status-prefix", `[400] {"detail":[{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}]}`, 400},
			{"mistral-litellm", optionalFieldProxyFault("litellm", `{"object":"error","message":{"detail":[{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}]},"type":"invalid_request_error","param":null,"code":null}`), 400},
			{"mistral-openrouter", optionalFieldProxyFault("openrouter", `{"object":"error","message":{"detail":[{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}]},"type":"invalid_request_error","param":null,"code":null}`), 400},
			{"gemini", `{"error":{"message":"Invalid JSON payload received. Unknown name \"store\": Cannot find field.","code":400}}`, 400},
			{"gemini-status-prefix", `{"error":{"message":"[400] Unknown name \"store\": Cannot find field.","code":400}}`, 400},
			{"plain-status-prefix", `[400] Unknown name "store": Cannot find field.`, 400},
			{"groq", `{"error":{"message":"The property 'store' is not supported","type":"invalid_request_error"}}`, 400},
			{"openai", `{"error":{"message":"Unsupported parameter: 'store' is not supported with this model.","param":"store","code":"unsupported_parameter"}}`, 400},
		} {
			t.Run(string(proto)+"/"+tt.name, func(t *testing.T) {
				f := &fake{t: t, reply: optionalFieldReply(proto)}
				f.refuse = func(b []byte) (int, string) {
					var v map[string]json.RawMessage
					json.Unmarshal(b, &v)
					if _, present := v["store"]; present {
						return tt.status, tt.reply
					}
					return 0, ""
				}
				setup(t, proto, f)
				srv := New()
				path, body := optionalFieldAsk(proto)
				request := string(withFields([]byte(body), map[string]any{"store": false, "metadata": map[string]string{"session": "synthetic"}}))
				for turn := range 2 {
					calls := f.calls
					code, reply := postTo(t, srv, path, request)
					if code != tt.status || reply != tt.reply || f.calls-calls != 1 {
						t.Fatalf("turn %d: %d after %d calls: %s", turn+1, code, f.calls-calls, reply)
					}
					var sent map[string]json.RawMessage
					json.Unmarshal(f.got, &sent)
					if string(sent["store"]) != "false" || sent["metadata"] == nil {
						t.Errorf("turn %d: options changed: %s", turn+1, f.got)
					}
				}
			})
		}
	}
}

func TestOptionalFieldMixedValidation(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		t.Run(string(proto), func(t *testing.T) {
			f := &fake{t: t, reply: optionalFieldReply(proto)}
			f.refuse = func(b []byte) (int, string) {
				var v map[string]json.RawMessage
				json.Unmarshal(b, &v)
				var detail []json.RawMessage
				if v["store"] != nil {
					detail = append(detail, json.RawMessage(`{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}`))
				}
				if string(v["metadata"]) == `"invalid"` {
					detail = append(detail, json.RawMessage(`{"type":"dict_type","loc":["body","metadata"],"msg":"Input should be a valid dictionary","input":"invalid"}`))
				}
				if len(detail) != 0 {
					reply, _ := json.Marshal(map[string]any{"detail": detail})
					return 422, string(reply)
				}
				return 0, ""
			}
			setup(t, proto, f)
			srv := New()
			path, body := optionalFieldAsk(proto)
			for turn, tt := range []struct {
				metadata any
				details  int
			}{
				{"invalid", 2},
				{map[string]string{"session": "synthetic"}, 1},
			} {
				calls := f.calls
				code, reply := postTo(t, srv, path, string(withFields([]byte(body), map[string]any{"store": false, "metadata": tt.metadata})))
				var failure struct{ Detail []json.RawMessage }
				if code != 422 || f.calls-calls != 1 || reply != f.sent || json.Unmarshal([]byte(reply), &failure) != nil || len(failure.Detail) != tt.details {
					t.Fatalf("turn %d: %d after %d calls: %s", turn+1, code, f.calls-calls, reply)
				}
				var sent map[string]json.RawMessage
				json.Unmarshal(f.got, &sent)
				want, _ := json.Marshal(tt.metadata)
				if string(sent["store"]) != "false" || string(sent["metadata"]) != string(want) {
					t.Errorf("turn %d: metadata lost or changed: %s", turn+1, f.got)
				}
			}
		})
	}
}

// Proxies carry the vendor's JSON error as text, sometimes with prose after it.
func optionalFieldProxyFault(proxy, raw string) string {
	if proxy == "litellm" {
		return string(mustJSON(map[string]any{"error": map[string]any{
			"message": "litellm.BadRequestError: MistralException - " + raw + "\nSee provider docs.",
			"type":    "invalid_request_error",
		}}))
	}
	return string(mustJSON(map[string]any{"error": map[string]any{
		"message": "Provider returned error",
		"code":    400,
		"metadata": map[string]any{
			"provider_name": "synthetic",
			"raw":           raw,
		},
	}}))
}

func optionalFieldAsk(proto provider.Protocol) (string, string) {
	if proto == provider.Responses {
		return "/v1/responses", `{"model":"m1","input":"hi","stream":true}`
	}
	return "/v1/chat/completions", `{"model":"m1","messages":[{"role":"user","content":"hi"}],"stream":true}`
}

func optionalFieldReply(proto provider.Protocol) string {
	if proto == provider.Responses {
		return sse(
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"ok"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","model":"m1","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}`)
	}
	return sse(
		`data: {"id":"c1","model":"m1","choices":[{"delta":{"content":"ok"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)
}

func TestPromptCacheRejectionKeepsOptionsAndKey(t *testing.T) {
	f := &fake{t: t, reply: optionalFieldReply(provider.Responses)}
	f.refuse = func(b []byte) (int, string) {
		var v map[string]json.RawMessage
		json.Unmarshal(b, &v)
		if _, present := v["prompt_cache_options"]; present {
			return 400, `{"error":{"message":"prompt_cache_options is not supported on this model","type":"invalid_request_error","param":"prompt_cache_options","code":"invalid_parameter"}}`
		}
		return 0, ""
	}
	setup(t, provider.Responses, f)
	srv := New()
	path, body := optionalFieldAsk(provider.Responses)
	request := string(withFields([]byte(body), map[string]any{"prompt_cache_options": map[string]string{"mode": "explicit"}, "prompt_cache_key": "k1"}))
	for turn := range 2 {
		calls := f.calls
		code, reply := postTo(t, srv, path, request)
		if code != 400 || reply != f.sent || f.calls-calls != 1 {
			t.Fatalf("turn %d: %d after %d calls: %s", turn+1, code, f.calls-calls, reply)
		}
		var sent map[string]json.RawMessage
		json.Unmarshal(f.got, &sent)
		if string(sent["prompt_cache_options"]) != `{"mode":"explicit"}` || string(sent["prompt_cache_key"]) != `"k1"` {
			t.Errorf("turn %d: options or key changed: %s", turn+1, f.got)
		}
	}
}

func TestServiceTierRejectionKeepsTier(t *testing.T) {
	f := &fake{t: t, reply: optionalFieldReply(provider.Responses)}
	f.refuse = func(b []byte) (int, string) {
		var v map[string]json.RawMessage
		json.Unmarshal(b, &v)
		if _, present := v["service_tier"]; present {
			return 400, `{"error":{"message":"litellm.BadRequestError: OpenAIException - 'priority' is not supported for 'service_tier' on this model. Received Model Group=gpt-6.1-sol\nAvailable Model Group Fallbacks=None","type":"invalid_request_error","param":null,"code":"400"}}`
		}
		return 0, ""
	}
	setup(t, provider.Responses, f)
	srv := New()
	path, body := optionalFieldAsk(provider.Responses)
	request := string(withFields([]byte(body), map[string]any{"service_tier": "priority", "metadata": map[string]string{"session": "synthetic"}}))
	for turn := range 2 {
		calls := f.calls
		code, reply := postTo(t, srv, path, request)
		if code != 400 || reply != f.sent || f.calls-calls != 1 {
			t.Fatalf("turn %d: %d after %d calls: %s", turn+1, code, f.calls-calls, reply)
		}
		var sent map[string]json.RawMessage
		json.Unmarshal(f.got, &sent)
		if string(sent["service_tier"]) != `"priority"` || sent["metadata"] == nil {
			t.Errorf("turn %d: tier or metadata changed: %s", turn+1, f.got)
		}
	}
}
