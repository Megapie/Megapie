package gateway

import (
	"bytes"
	"encoding/json"
)

// continueText is the user turn asked after a conversation the client
// ended with the assistant's message, for a model that takes no prefill.
const continueText = "Continue."

// compactLastText is that user turn when the conversation is an agent
// compacting it with the ask in the system prompt (compacting): "Continue."
// there reads as going on with the task, and the summary isn't written.
const compactLastText = "Write the summary of the conversation above that the system prompt asks for."

// modelLastAsk is the user turn put after a conversation ending with the
// model's turn, for an upstream that takes none (buildCodeAssistSent).
func modelLastAsk(r *Request) string {
	if compacting(r) {
		return compactLastText
	}
	return continueText
}

// geminiUserLastBody is a Gemini request relayed as the client sent it,
// made to end with the user's turn when it ends with the model's and that
// content makes no call: Vertex AI turns such contents away ("Requests
// ending with a model turn are not supported"), and a translated request
// never goes out so (modelLastAsk). Antigravity sends its tools' results
// as "model" (#650), and after a background task the task's report as
// text beside them (#8872): the results go in a user turn, what follows
// them in another (Vertex AI takes a response beside text as two turns,
// #1533), and what came before them stays the model's. A model turn with
// no result is followed by continueText. False when the body is unchanged.
func geminiUserLastBody(body []byte) ([]byte, bool) {
	var m map[string]json.RawMessage
	if decodeJSONView(body, &m) != nil {
		return body, false
	}
	var contents []json.RawMessage
	if decodePart(m["contents"], &contents, shareRaw) != nil || len(contents) == 0 {
		return body, false
	}
	var last struct {
		Role  string            `json:"role"`
		Parts []json.RawMessage `json:"parts"`
	}
	if decodePart(contents[len(contents)-1], &last, shareRaw) != nil || last.Role != "model" {
		return body, false
	}
	type content struct {
		Role  string            `json:"role"`
		Parts []json.RawMessage `json:"parts"`
	}
	var before, results, after []json.RawMessage
	hasRaw := func(raw json.RawMessage) bool { return len(raw) > 0 && !bytes.Equal(raw, []byte("null")) }
	for _, raw := range last.Parts {
		var p struct {
			FunctionCall     json.RawMessage `json:"functionCall"`
			FunctionCallS    json.RawMessage `json:"function_call"`
			FunctionResponse json.RawMessage `json:"functionResponse"`
			FunctionRespS    json.RawMessage `json:"function_response"`
		}
		decodePart(raw, &p, shareRaw)
		switch {
		case hasRaw(p.FunctionCall) || hasRaw(p.FunctionCallS):
			return body, false // the model's call, answered next
		case hasRaw(p.FunctionResponse) || hasRaw(p.FunctionRespS):
			results = append(results, raw)
		case len(results) == 0:
			before = append(before, raw)
		default:
			after = append(after, raw)
		}
	}
	var turns []content
	if len(results) == 0 {
		text, _ := json.Marshal(map[string]string{"text": continueText})
		turns = []content{{"user", []json.RawMessage{text}}}
	} else {
		contents = contents[:len(contents)-1]
		if len(before) > 0 {
			turns = append(turns, content{"model", before})
		}
		turns = append(turns, content{"user", results})
		if len(after) > 0 {
			turns = append(turns, content{"user", after})
		}
	}
	for _, c := range turns {
		b, err := json.Marshal(c)
		if err != nil {
			return body, false
		}
		contents = append(contents[:len(contents):len(contents)], b)
	}
	m["contents"], _ = json.Marshal(contents)
	out, err := json.Marshal(m)
	if err != nil {
		return body, false
	}
	return out, true
}
