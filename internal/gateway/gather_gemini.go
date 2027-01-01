package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// gatherGemini reads a Gemini stream into the one GenerateContentResponse a
// client that asked generateContent is given: each candidate's parts one
// after another, a text the stream only cut joined again, and of everything
// else what the stream said last. The thought parts are left out unless the
// client asked for its thoughts, as Google leaves them out: a MegaPie in
// between streams them all the same (Request.hideThoughts). A stream that
// ends with no candidate finished and no prompt refused is not a whole reply.
func gatherGemini(rd io.Reader, thoughts bool) ([]byte, int, error) {
	whole := obj{}
	candidates := map[int]*geminiCandidate{}
	var failure []byte
	failed := errors.New("the stream said an error")
	err := readSSE(rd, func(_, data string) error {
		if strings.TrimSpace(data) == "[DONE]" { // some relays'
			return nil
		}
		var chunk obj
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return err
		}
		if e := chunk["error"]; e != nil && !isJSONNull(e) {
			failure = []byte(data)
			return failed
		}
		var said []obj
		if c := chunk["candidates"]; c != nil {
			if err := json.Unmarshal(c, &said); err != nil {
				return err
			}
			delete(chunk, "candidates")
		}
		maps.Copy(whole, chunk)
		for _, c := range said {
			i := 0
			json.Unmarshal(c["index"], &i)
			if candidates[i] == nil {
				candidates[i] = &geminiCandidate{fields: obj{}, content: obj{}, thoughts: thoughts}
			}
			if err := candidates[i].add(c); err != nil {
				return err
			}
		}
		return nil
	})
	if failure != nil {
		status := eventStatus(string(failure))
		if status == 0 {
			status = streamStatus(provider.APIError(failure, string(failure)))
		}
		return failure, status, nil
	}
	if err != nil {
		return nil, 502, err
	}
	ended := len(candidates) == 0 && whole["promptFeedback"] != nil
	var list []obj
	for _, i := range slices.Sorted(maps.Keys(candidates)) {
		c := candidates[i]
		ended = ended || str(c.fields, "finishReason") != ""
		list = append(list, c.done())
	}
	if !ended {
		return nil, 502, errEndedShort
	}
	if list != nil {
		whole["candidates"] = raw(list)
	}
	return raw(whole), 200, nil
}

// geminiCandidate is a candidate as the chunks of its stream add up.
type geminiCandidate struct {
	fields, content obj
	thoughts        bool // given its thought parts
	parts           []obj
	// text is the last part's while it may go on (texting)
	text    strings.Builder
	texting bool
}

func (c *geminiCandidate) add(said obj) error {
	var content obj
	if v := said["content"]; v != nil {
		if err := json.Unmarshal(v, &content); err != nil {
			return err
		}
	}
	var parts []obj
	if v := content["parts"]; v != nil {
		if err := json.Unmarshal(v, &parts); err != nil {
			return err
		}
	}
	maps.Copy(c.fields, said)
	maps.Copy(c.content, content)
	for _, p := range parts {
		if string(p["thought"]) == "true" && !c.thoughts {
			continue
		}
		plain := p["text"] != nil
		for k := range p {
			plain = plain && (k == "text" || k == "thought")
		}
		if !plain || !c.texting || string(p["thought"]) != string(c.parts[len(c.parts)-1]["thought"]) {
			c.endText()
			c.parts = append(c.parts, p)
		}
		if c.texting = plain; plain {
			c.text.WriteString(str(p, "text"))
		}
	}
	return nil
}

func (c *geminiCandidate) endText() {
	if c.texting {
		c.parts[len(c.parts)-1]["text"] = raw(c.text.String())
		c.text.Reset()
	}
}

// done is the candidate whole.
func (c *geminiCandidate) done() obj {
	c.endText()
	if c.parts != nil {
		c.content["parts"] = raw(c.parts)
	}
	if len(c.content) > 0 {
		c.fields["content"] = raw(c.content)
	}
	return c.fields
}
