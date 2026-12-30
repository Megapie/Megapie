package gateway

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// ---- Google Code Assist (provider side) --------------------------------------
//
// Gemini CLI signs in with Google and talks to Code Assist
// (cloudcode-pa.googleapis.com), which takes a Gemini request wrapped in an
// envelope — {model, project, request} — and streams replies wrapped the
// same way, {response}. The gateway builds {model, request}; the account
// adds the project and the ids its app sends when it signs the request.

// skipSignature stands in for a thought signature on a function call the
// model didn't make here: Google checks the ones Gemini 3 hands out, and
// this one tells it not to.
const skipSignature = "skip_thought_signature_validator"

// accountAgent is the agent behind p's account, and "" where p is one of the
// user's own and has none: the question a rule keyed by the account has to be
// able to answer for, and one a provider's id cannot answer — a relay added
// under a built-in's id is that relay and not that account.
func accountAgent(p provider.Provider) string {
	if p.Account == nil {
		return ""
	}
	return p.Account.Agent
}

func codeAssistBody(p provider.Provider, r *Request, model string) ([]byte, string) {
	sent := p.OwnModelID(model)
	level := ""
	if slices.Contains(gemini4Levels, r.Effort) && p.PluginVariant(model, r.Effort) && !geminiVersion.MatchString(strings.ToLower(sent)) {
		level = r.Effort
	}
	return buildCodeAssistSent(r, sent, p.Account.Agent, level), sent
}

func buildCodeAssistSent(r *Request, sent, agent, level string) []byte {
	req, err := marshalBody(codeAssistInner(r, sent, agent, true, level), "")
	if err != nil {
		return nil
	}
	b := make([]byte, 0, len(`{"model":,"request":}`)+jsonStringSize(sent)+len(req))
	b = appendJSONString(append(b, `{"model":`...), sent)
	return append(append(append(b, `,"request":`...), req...), '}')
}

// codeAssistInner is the request inside the envelope of buildCodeAssistSent.
// asGiven keeps what a client gave as JSON (a call's arguments, a schema) in
// the order it gave its keys in, as Code Assist is sent it; otherwise it is
// as decoding and encoding it again writes it (sortedJSON), as the Gemini
// API and Vertex AI are sent it.
func codeAssistInner(r *Request, sent, agent string, asGiven bool, level string) map[string]any {
	given := sortedJSON
	if asGiven {
		given = func(raw json.RawMessage) json.RawMessage { return raw }
	}
	r = responseInstructions(r)
	vx := agent == "vertex"
	claude := strings.Contains(strings.ToLower(sent), "claude")
	var names callNames
	msgs := dropSecondAnswers(r.Messages)
	turns := newGeminiTurns(msgs)
	// parts are what a message says, copied into its turn, and made once
	// for all messages
	var parts []geminiPart
	for i := range msgs {
		m := &msgs[i]
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts = parts[:0]
		// signed: a step Gemini signed, whose later calls go without, as
		// Gemini signs the first (#1445, as chat's #687)
		signed := false
		for j := range m.Parts {
			if p := &m.Parts[j]; p.Kind == ToolCall && p.Signature != "" {
				signed = true
			}
		}
		for j := range m.Parts {
			p := &m.Parts[j]
			switch p.Kind {
			case Text:
				if p.Text != "" || (p.Signature != "" && !claude) {
					part := geminiPart{text: p.Text}
					if !claude {
						// Gemini's signature on its text, back as it gave it
						part.signature = p.Signature
					}
					parts = append(parts, part)
				}
			case Image, File:
				if p.Data != "" {
					parts = append(parts, geminiInline(p.MediaType, p.Data))
				} else if p.URL != "" {
					parts = append(parts, geminiPart{kind: gemFile, name: p.MediaType, text: p.URL})
				}
			case ToolCall:
				names.add(p.ID, p.Name)
				part := geminiPart{kind: gemCall, name: geminiCallName(p.Name), id: p.ID, args: argsOf(*p), asGiven: asGiven}
				switch {
				case claude:
					part.signature = skipSignature
				case p.Signature != "":
					// Gemini's own signature, back as it gave it (#1445)
					part.signature = p.Signature
				case !signed:
					part.signature = skipSignature
				}
				parts = append(parts, part)
			case ToolResult:
				// the name of the call it answers, else the one the
				// result carries itself (a Gemini client's), never none
				name := geminiCallName(names.of(p.CallID), p.Name)
				key := "output"
				if p.IsError {
					key = "error"
				}
				parts = append(parts, geminiPart{kind: gemResponse, name: name, id: p.CallID, key: key, text: p.Text})
				// the images a tool returned follow its response, as Gemini
				// CLI sends a file it read
				for _, im := range p.Images {
					if im.Data != "" {
						part := geminiInline(im.MediaType, im.Data)
						part.ofTool = true
						parts = append(parts, part)
					} else if im.URL != "" {
						parts = append(parts, geminiPart{kind: gemFile, name: im.MediaType, text: im.URL, ofTool: true})
					}
				}
				// the recordings it returned follow as its images do
				for _, a := range p.Audio {
					if a.Data != "" {
						part := geminiInline(a.MediaType, a.Data)
						part.ofTool = true
						parts = append(parts, part)
					}
				}
			}
			// thinking isn't sent back: its signatures belong to whoever
			// made them, and Google turns away ones it didn't
		}
		// what the user said goes in a turn of its own after the tools'
		// responses: Gemini answers a turn mixing a functionResponse with
		// text "Requests ending with a model turn are not supported" (#1533,
		// yycsyu: Codex's compaction prompt after a tool's output), and takes
		// the two as separate turns.
		if role == "user" && hasResponse(parts) {
			said := func(p geminiPart) bool { return p.kind != gemResponse && (!p.ofTool || vx) }
			if slices.ContainsFunc(parts, said) {
				var tools, images, words []geminiPart
				for _, part := range parts {
					switch {
					case !said(part):
						tools = append(tools, part)
					case part.ofTool:
						// Vertex AI turns a response turn with an image in
						// it away the same way (Codex's view_image: "Viewed
						// an image", then the 400; Voo_Ler on X): the image
						// goes in the user turn after the response
						images = append(images, part)
					default:
						words = append(words, part)
					}
				}
				turns.add(role, tools)
				turns.add(role, append(images, words...))
				continue
			}
		}
		turns.add(role, parts)
	}
	contents := pairFunctionTurns(turns.done())
	if len(contents) > 0 && contents[0].role == "model" {
		// Gemini turns away a history that opens with the model's turn
		// (what an agent's compaction can leave): "function call turn comes
		// immediately after a user turn". Gemini CLI's hardenHistory puts
		// this user turn before it, and so does this.
		contents = slices.Insert(contents, 0, geminiTurn{role: "user", parts: []geminiPart{{text: "[Continuing from previous AI thoughts...]"}}})
	}
	if n := len(contents); n > 0 && contents[n-1].role == "model" {
		// nor one that ends with it: "Requests ending with a model turn
		// are not supported" on Vertex AI, Code Assist and Antigravity
		// alike (yycsyu: Codex compacting on gemini-3.8-flash). A user
		// turn goes after it, as Gemini CLI keeps its history ending
		contents = append(contents, geminiTurn{role: "user", parts: []geminiPart{{text: modelLastAsk(r)}}})
	}
	req := map[string]any{"contents": contents}
	if r.System != "" {
		req["systemInstruction"] = map[string]any{"role": "user", "parts": []map[string]any{{"text": r.System}}}
	}

	if len(r.Tools) > 0 && r.ToolChoice != "none" {
		tools := &geminiTools{decls: make([]geminiDecl, 0, len(r.Tools)), key: "parametersJsonSchema", asGiven: asGiven}
		w := newRefWork() // one bound for the request's schemas together
		for _, t := range r.Tools {
			d := geminiDecl{name: geminiFuncName(t.Name), description: t.Description}
			schema := t.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			// with the $ref loops Vertex AI turns away broken
			// (ref_loops.go, #9463)
			d.schema = refLoopsRaw(schema, w)
			tools.decls = append(tools.decls, d)
		}
		req["tools"] = tools
		mode := "AUTO"
		fc := map[string]any{}
		switch {
		case r.ToolChoice == "required":
			mode = "ANY"
		case strings.HasPrefix(r.ToolChoice, "name:"):
			mode = "ANY"
			fc["allowedFunctionNames"] = []string{geminiFuncName(strings.TrimPrefix(r.ToolChoice, "name:"))}
		}
		fc["mode"] = mode
		req["toolConfig"] = map[string]any{"functionCallingConfig": fc}
	} else if google := googleToolsFor(r, sent); r.WebSearch || len(google) > 0 {
		// Google's own search, which Code Assist runs on Gemini as long as
		// no function is declared beside it (codeAssistSearches), and the
		// client's other Google tools (URL context, code execution)
		var tools []any
		if r.WebSearch {
			tools = append(tools, map[string]any{"googleSearch": map[string]any{}})
		}
		for _, t := range google {
			tools = append(tools, given(t))
		}
		req["tools"] = tools
	}

	gen := map[string]any{}
	if r.MaxTokens > 0 {
		gen["maxOutputTokens"] = r.MaxTokens
	}
	if r.Temp != nil {
		gen["temperature"] = *r.Temp
	}
	if r.TopP != nil {
		gen["topP"] = *r.TopP
	}
	if len(r.Stop) > 0 {
		gen["stopSequences"] = r.Stop
	}
	var tc map[string]any
	switch {
	case vx:
		tc = vertexThinking(r, sent)
	case level != "":
		tc = map[string]any{"includeThoughts": true, "thinkingLevel": level}
	default:
		tc = thinkingConfig(r, sent, claude)
	}
	if tc != nil {
		gen["thinkingConfig"] = tc
		// Claude's answer has to have room past its thinking
		if b, ok := tc["thinkingBudget"].(int); ok && claude && gen["maxOutputTokens"] == nil {
			gen["maxOutputTokens"] = b + 32000
		}
	}
	if r.Format != nil {
		// the answer as JSON, of the client's schema when it gave one
		gen["responseMimeType"] = "application/json"
		if sc := r.Format.schema(); len(sc) > 0 {
			gen["responseJsonSchema"] = given(sc)
		}
	}
	if catalog.DrawsID(sent) || r.draws {
		// an image model draws only when asked for images too: one named
		// for them, or any asked to draw (a plugin's that says it does)
		gen["responseModalities"] = []string{"TEXT", "IMAGE"}
	}
	if len(r.ImageConfig) > 0 {
		// the size and shape a Gemini client asked its image drawn at, as
		// it asked them: left out, the model drew at its default size
		// (#3820)
		gen["imageConfig"] = given(r.ImageConfig)
	}
	if len(gen) > 0 {
		req["generationConfig"] = gen
	}
	return req
}

// googleToolsFor are the client's Google tools (GoogleTools) the model
// sent is given: Gemini's, not Claude's or GPT-OSS's on Antigravity nor an
// image model's, which turn Google's tools away (searchModel).
func googleToolsFor(r *Request, sent string) []json.RawMessage {
	if len(r.GoogleTools) == 0 || !searchModel(sent) {
		return nil
	}
	return r.GoogleTools
}

// dropSecondAnswers leaves out a tool result whose call an earlier result
// already answered, with the images it carried: the first answer stands, as
// pairToolMessages and pairToolBlocks keep it for a Chat or Messages
// upstream. Google turns a call turn away when its functionResponse count
// differs from its functionCall count, so a client that answers one call
// twice (#2262) had every later turn refused. A call made again under the
// same id takes an answer of its own, and a result with no id is left as
// it is. msgs is not changed: a fallback builds from the same request.
func dropSecondAnswers(msgs []Message) []Message {
	if answeredOnce(msgs) {
		return msgs
	}
	var out []Message
	answered := map[string]bool{}
	for i, m := range msgs {
		var parts []Part
		for j, p := range m.Parts {
			switch {
			case p.Kind == ToolCall && p.ID != "":
				delete(answered, p.ID)
			case p.Kind == ToolResult && p.CallID != "" && p.Standalone == nil:
				if answered[p.CallID] {
					if parts == nil {
						parts = append(make([]Part, 0, len(m.Parts)), m.Parts[:j]...)
					}
					if out == nil {
						out = append(make([]Message, 0, len(msgs)), msgs[:i]...)
					}
					continue
				}
				answered[p.CallID] = true
			}
			if parts != nil {
				parts = append(parts, p)
			}
		}
		if out == nil {
			continue
		}
		if parts != nil {
			if len(parts) == 0 {
				continue
			}
			m.Parts = parts
		}
		out = append(out, m)
	}
	if out == nil {
		return msgs
	}
	return out
}

// answeredOnce says that dropSecondAnswers has nothing to leave out: each
// result answers a call that waits for one. It is false too for a result
// that answers no call before it, or one more than slabMost calls back.
func answeredOnce(msgs []Message) bool {
	var few [slabMost]string
	waiting := few[:0]
	for i := range msgs {
		for j := range msgs[i].Parts {
			switch p := &msgs[i].Parts[j]; {
			case p.Kind == ToolCall && p.ID != "":
				if slices.Contains(waiting, p.ID) {
					continue
				}
				if len(waiting) == slabMost {
					waiting = slices.Delete(waiting, 0, 1)
				}
				waiting = append(waiting, p.ID)
			case p.Kind == ToolResult && p.CallID != "" && p.Standalone == nil:
				at := slices.Index(waiting, p.CallID)
				if at < 0 {
					return false
				}
				waiting = slices.Delete(waiting, at, at+1)
			}
		}
	}
	return true
}

// interruptedToolNote is the result a call left unanswered is answered
// with, the words the chat build gives such a call (pairToolMessages).
const interruptedToolNote = "[The result of this tool call is unavailable: the turn was interrupted.]"

// pairFunctionTurns answers a model turn's function calls in the turn
// right after it, as Google's API reads its histories ("Please ensure
// that the number of function response parts is equal to the number of
// function call parts of the function call turn"): a call the client
// answers nowhere — an interrupted turn leaves its call pending, and
// Google turns every later turn of the conversation away with 400 over
// the one — is answered with the synthetic result the chat build gives
// such a call (pairToolMessages, #1275). The answer goes in the turn that
// follows the calls when that turn already holds answers, and otherwise
// in a turn of its own before it: a user turn mixing a functionResponse
// with text is turned away too (#1533). A call with no id counts as
// answered by a response of its name with no id.
func pairFunctionTurns(contents []geminiTurn) []geminiTurn {
	settled := true
	for i := range contents {
		if contents[i].role == "model" && !(i+1 < len(contents) && answeredNext(contents[i].parts, contents[i+1].parts)) && holdsCall(contents[i].parts) {
			settled = false
			break
		}
	}
	if settled {
		return contents
	}
	answered := map[string]bool{}
	answeredName := map[string]bool{}
	for i := range contents {
		for j := range contents[i].parts {
			switch p := &contents[i].parts[j]; {
			case p.kind != gemResponse:
			case p.id != "":
				answered[p.id] = true
			default:
				answeredName[p.name] = true
			}
		}
	}
	out := make([]geminiTurn, 0, len(contents)+2)
	for i, c := range contents {
		out = append(out, c)
		if c.role != "model" {
			continue
		}
		var synth []geminiPart
		for j := range c.parts {
			p := &c.parts[j]
			if p.kind != gemCall || p.id != "" && answered[p.id] || p.id == "" && answeredName[p.name] {
				continue
			}
			synth = append(synth, geminiPart{kind: gemResponse, name: geminiCallName(p.name), id: p.id, key: "output", text: interruptedToolNote})
		}
		if len(synth) == 0 {
			continue
		}
		if i+1 < len(contents) && contents[i+1].role == "user" && hasResponse(contents[i+1].parts) {
			contents[i+1].parts = append(synth, contents[i+1].parts...)
			continue
		}
		out = append(out, geminiTurn{role: "user", parts: synth, responds: true})
	}
	return out
}

func holdsCall(parts []geminiPart) bool {
	return slices.ContainsFunc(parts, func(p geminiPart) bool { return p.kind == gemCall })
}

// answeredNext says that every call in parts has its answer in next, the
// turn after. No more than slabMost of next are looked through for each.
func answeredNext(parts, next []geminiPart) bool {
	next = next[:min(len(next), slabMost)]
	for i := range parts {
		p := &parts[i]
		if p.kind != gemCall {
			continue
		}
		if !slices.ContainsFunc(next, func(r geminiPart) bool {
			return r.kind == gemResponse && r.id == p.id && (p.id != "" || r.name == p.name)
		}) {
			return false
		}
	}
	return true
}

// thinkingConfig says how hard the model should think: a level for
// Gemini 3 and later (geminiGeneration), a budget for the rest. A model
// that doesn't think gets none.
//
// Gemini 3's levels: medium goes as medium to Flash, and up to high to
// Pro, which took low and high only (3 Pro). A later Gemini is sent the
// medium it was asked, already fitted to its own levels (fitFor):
// gemini-4-argon has low, medium and high (#2083); so is one named with no
// generation whose levels have it (gemini-pro-latest). Minimal goes at low:
// 3.7 and 3.8 Flash have none (AI Studio answers 3.8's with a 400), and the id
// here doesn't say which Flash serves it (Gemini CLI's 3.5 Flash goes out as
// 3.8 Flash where that is rolled out). Reasoning off otherwise (the auto mode classifier's least level) goes at
// low, which every Gemini 3 text model takes; an image model may have no
// low (3.1 Flash Image: minimal and high), and goes at high.
func thinkingConfig(r *Request, model string, claude bool) map[string]any {
	m := strings.ToLower(model)
	if strings.HasPrefix(m, "gpt-oss") || claude && !strings.Contains(m, "thinking") {
		return nil
	}
	if r.Effort == "" && !r.Thinking {
		// Claude asked to think still has to be told how much
		if !claude {
			return nil
		}
	}
	tc := map[string]any{"includeThoughts": true}
	if gen := geminiGeneration(m); gen >= 3 || strings.HasPrefix(m, "gemini-pro-agent") {
		effort := r.Effort
		if effort != "" {
			level := "high"
			switch {
			case effort == "low":
				level = "low"
			case offEffort(effort) && !catalog.DrawsID(m):
				level = "low"
			case effort == "medium" && (strings.Contains(m, "flash") || gen > 3 ||
				!geminiVersion.MatchString(m) && slices.Contains(catalog.EffortsOf(m), "medium")):
				level = "medium"
			case effort == "xhigh" && gen >= 4:
				// xhigh is Gemini 4's own level (Google's generateContent
				// reference lists MINIMAL, LOW, MEDIUM, HIGH, XHIGH), so a
				// custom Gemini provider's xhigh goes up as xhigh, not held
				// at high. The effort is already fitted to the model's own
				// levels (fitFor), so xhigh arrives only for a model whose
				// catalog has it (gemini-4-neon), or one whose levels aren't
				// known; every Gemini 3 turns a thinking level xhigh away.
				level = "xhigh"
			}
			tc["thinkingLevel"] = level
		}
		return tc
	}
	if off, _, _, ok := vertexBudgets(strings.TrimPrefix(m, "models/")); ok && r.ThinkOff && !claude {
		// reasoning turned off (a Chat client's effort none, the routing
		// classifier's ask) goes as 2.5's off budget, as on Vertex AI:
		// 0 for Flash and Flash-Lite, Pro's least, 128. It went as low's
		// 4096 (tangtang969 on X: a classifier that doesn't think is
		// faster)
		return map[string]any{"thinkingBudget": off}
	}
	budget := budgetOf(effortOf(r.Effort))
	if claude && r.MaxTokens > 0 && budget >= r.MaxTokens {
		budget = r.MaxTokens - 1
		if budget < 1024 {
			return nil
		}
	}
	tc["thinkingBudget"] = budget
	return tc
}

// geminiVersion is the major version in a Gemini model's id, as the id
// names it: gemini-4-argon, models/gemini-3.8-flash, gemini-2.5-pro.
var geminiVersion = lazyre.New(`(?:^|/)gemini-(\d+)`)

// geminiUnnumbered is a Gemini id that names no generation: gemini-helium,
// gemini-flash-latest, a vendor's prefix before it or not.
var geminiUnnumbered = lazyre.New(`(?:^|/)gemini-[a-z]`)

// geminiGeneration is the generation of Gemini model names. From Gemini 3 a
// model is told a thinking level; Gemini 4 turns a budget away with
// "Thinking budget is not supported for this model. Use thinking level
// instead." (#2083), so a new generation isn't sent one either.
//
// Google names some models with no generation at all: Gemini 4 Helium is
// gemini-helium, and it was asked a budget it turns away (#10702). For such
// an id the thinking levels models.dev lists say it: it lists levels for a
// model told a level and a budget's range for one told a budget (2.5), so
// one with levels is a 3 at least, and one with xhigh, a level Gemini 4
// brought, is a 4. An id with no levels known is 0, and keeps its budget
// until it turns one away (geminiBudgetAsLevel).
func geminiGeneration(model string) int {
	if m := geminiVersion.FindStringSubmatch(model); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if !geminiUnnumbered.MatchString(model) {
		return 0
	}
	switch levels := catalog.EffortsOf(model); {
	case slices.Contains(levels, "xhigh"):
		return 4
	case len(levels) > 0:
		return 3
	}
	return 0
}

// ownShape is whether a schema says what it is beside its anyOf or
// oneOf: a type that isn't only null, properties or items.
func ownShape(x map[string]any) bool {
	if x["properties"] != nil || x["items"] != nil {
		return true
	}
	switch t := x["type"].(type) {
	case string:
		return t != "null"
	case []any:
		for _, e := range t {
			if e != "null" {
				return true
			}
		}
	}
	return false
}

// codeAssistDecoder reads Code Assist's stream: Gemini chunks, each wrapped
// in {response}.
type codeAssistDecoder struct {
	started bool
	tools   bool
	stopped bool
	partial *geminiPartialCall
	// searched is a googleSearch's grounding told already: it is given
	// again with each chunk after it
	searched bool
	usage    *Usage
	prompt   promptCount
	// held is text that may be the start of a call the model wrote out as
	// text (see textCall), kept back until it is one or isn't
	held string
}

func (d *codeAssistDecoder) decode(data string, emit func(Event)) error {
	var ch struct {
		Response *geminiChunk `json:"response"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
		geminiChunk
	}
	if err := json.Unmarshal([]byte(data), &ch); err != nil {
		// an error in a shape of its own is still the reply's end (#1933)
		if e, ok := carriedError(data); ok {
			emit(e)
		}
		return nil
	}
	if ch.Error != nil {
		// at the status it names, Google's code: a 400 INVALID_ARGUMENT
		// is the request's fault, never asked again nor the account's
		// (sse_bare.go)
		emit(Event{Kind: KError, Text: cmp.Or(ch.Error.Message, streamErrorText(data)), Status: cmp.Or(namedStatus([]byte(data)), eventStatus(data))})
		return nil
	}
	c := ch.geminiChunk
	if ch.Response != nil {
		c = *ch.Response
	}
	if c.UsageMetadata != nil {
		u := c.UsageMetadata
		tier := tierWord(u.ServiceTier)
		if tier == "" && d.usage != nil {
			tier = d.usage.Tier
		}
		fit := d.prompt.fit(Usage{CacheRead: u.Cached, Output: u.Candidates + u.Thoughts, Reasoning: u.Thoughts, Tier: tier}, u.Prompt)
		d.usage = &fit
	}
	if !d.started {
		d.started = true
		// the prompt's count rides on the first chunk: told at the start,
		// as Anthropic's message_start tells it, which Claude Code's
		// context meter reads before the turn ends (#1887)
		var prompt Usage
		if d.usage != nil {
			prompt = Usage{Input: d.usage.Input, CacheRead: d.usage.CacheRead}
		}
		emit(Event{Kind: KStart, MsgID: c.ResponseID, Model: c.ModelVersion, Usage: prompt})
	}
	for _, cand := range c.Candidates {
		for _, p := range cand.Content.Parts {
			switch {
			case p.FunctionCall != nil:
				d.flush(emit)
				if err := d.functionCall(p, emit); err != nil {
					return err
				}
			case p.Thought:
				d.flush(emit)
				if p.Text != "" {
					emit(Event{Kind: KThink, Text: p.Text})
				}
				if p.Signature != "" {
					emit(Event{Kind: KSig, Text: p.Signature})
				}
			case p.InlineData != nil && p.InlineData.Data != "":
				// a picture an image model drew (gemini-*-image): its
				// thought images, drafts on the way, stay with the
				// reasoning above (#620)
				d.flush(emit)
				emit(Event{Kind: KImage, Name: p.InlineData.MimeType, Text: p.InlineData.Data})
			case p.ExecutableCode != nil || p.CodeExecutionResult != nil:
				// what Google's codeExecution ran and gave back, as text
				// in the answer: no other API has a part for code Google
				// ran, and left out the answer read as if it had none
				d.text(ranCode(p), emit)
			case p.Text != "" || p.Signature != "":
				d.text(p.Text, emit)
				if p.Signature != "" {
					// Gemini's signature on its text, after it (#1445)
					d.flush(emit)
					emit(Event{Kind: KTextSig, Text: p.Signature})
				}
			}
		}
		if g := cand.GroundingMetadata; g != nil && !d.searched {
			// what googleSearch found: the pages, by their site's name and
			// an address of Google's that leads to them
			var hits []Hit
			for _, c := range g.GroundingChunks {
				if c.Web != nil && c.Web.URI != "" {
					hits = append(hits, Hit{Title: cmp.Or(c.Web.Title, c.Web.URI), URL: c.Web.URI})
				}
			}
			if len(hits) > 0 || len(g.WebSearchQueries) > 0 {
				d.flush(emit)
				d.searched = true
				emit(Event{Kind: KSearch, Text: strings.Join(g.WebSearchQueries, "; "), Hits: hits})
			}
		}
		if cand.FinishReason != "" && !d.stopped {
			d.flush(emit)
			if !d.tools && (cand.FinishReason == "MALFORMED_FUNCTION_CALL" || cand.FinishReason == "UNEXPECTED_TOOL_CALL") {
				// the model made a call and Google would not take it as one
				// ("Malformed function call: call:default_api:Name{…}"): the
				// call is in the message, whole, and the client can run it.
				// Left alone the reply read as empty, though it had cost
				// tokens, and was asked again for nothing (fwxkogaia on X)
				if i := strings.Index(cand.FinishMessage, callMarker); i >= 0 {
					if name, args, n := textCall(cand.FinishMessage[i:]); n > 0 {
						d.tools = true
						emit(Event{Kind: KToolStart, ID: "call_" + newID(), Name: toolOfCall(name)})
						emit(Event{Kind: KToolArgs, Text: string(args)})
					}
				}
			}
			stop := stopFromGemini(cand.FinishReason)
			if d.partial != nil && stop == "stop" {
				return errEndedShort
			}
			d.stopped = true
			if d.tools && stop == "stop" {
				stop = "tool"
			}
			emit(Event{Kind: KStop, Stop: stop})
		}
	}
	if d.stopped && d.usage != nil {
		emit(Event{Kind: KUsage, Usage: *d.usage})
		d.usage = nil
	}
	return nil
}

// ranCode is a part of Google's codeExecution as text: the code in a
// fence named for its language, what it printed in a plain one, and an
// outcome other than OUTCOME_OK said beside it.
func ranCode(p gPart) string {
	if c := p.ExecutableCode; c != nil {
		return "\n```" + strings.ToLower(c.Language) + "\n" + strings.TrimRight(c.Code, "\n") + "\n```\n"
	}
	r := p.CodeExecutionResult
	var b strings.Builder
	if r.Outcome != "" && r.Outcome != "OUTCOME_OK" {
		b.WriteString("\n" + r.Outcome + ":")
	}
	if out := strings.TrimRight(r.Output, "\n"); out != "" {
		b.WriteString("\n```\n" + out + "\n```\n")
	}
	return b.String()
}

// Gemini's own tools live in a namespace, default_api, and a model now and
// then names one of the client's with it: as a call's name
// (default_api:bash), or, on Antigravity, as a whole call written out in
// its reply's text — "Let's look.call:default_api:bash{command:ls}" — with
// no call made (#636). Either way the client is left with nothing it can
// run, so the decoder takes the namespace off a call's name and makes a
// call written out in text the call it meant. Text that only looks like
// the start of one is held back until it is one or isn't.
const callMarker = "call:" + geminiNamespace + ":"

const geminiNamespace = "default_api"

// nameLead stands before a tool name Google would turn away.
const nameLead = "_x_"

// geminiFuncName is a tool's name as Google takes it: a function name
// starts with a letter or an underscore, so one that starts with a digit or
// a dash (MCP tools named for their server's id) turned the whole request
// away as "Request contains an invalid argument" (fwxkogaia on X). The
// decoder takes nameLead off again.
func geminiFuncName(n string) string {
	if n != "" && (n[0] >= '0' && n[0] <= '9' || n[0] == '-' || n[0] == '.' || n[0] == ':') {
		return nameLead + n
	}
	return n
}

// unnamedTool is the name a functionCall or functionResponse goes with
// when nothing names its function.
const unnamedTool = "tool"

// geminiCallName is the first of names that names something, as Google
// takes a function's name (geminiFuncName), and unnamedTool when none
// does: Google turns a functionCall or functionResponse with no name
// away, and the whole request with it ("contents[2].parts[0].
// function_response.name: Name cannot be empty", #9765). Every
// functionCall and functionResponse magpie writes takes its name here.
func geminiCallName(names ...string) string {
	for _, n := range names {
		if n != "" {
			return geminiFuncName(n)
		}
	}
	return unnamedTool
}

// toolOfCall is a call's tool name without Gemini's namespace.
func toolOfCall(name string) string {
	for _, sep := range []string{":", "."} {
		if t, ok := strings.CutPrefix(name, geminiNamespace+sep); ok && t != "" {
			name = t
			break
		}
	}
	return strings.TrimPrefix(name, nameLead)
}

// maxHeld bounds a call written out as text: one that goes on longer is
// taken for text after all.
const maxHeld = 256 << 10

// text passes a text part on, making any call written out in it a call.
func (d *codeAssistDecoder) text(s string, emit func(Event)) {
	s = d.held + s
	d.held = ""
	say := func(t string) {
		if t != "" {
			emit(Event{Kind: KText, Text: t})
		}
	}
	for s != "" {
		i := strings.Index(s, callMarker)
		if i < 0 {
			// a tail that may be the start of the marker waits for the
			// next part
			k := len(callMarker) - 1
			for ; k > 0 && !strings.HasSuffix(s, callMarker[:k]); k-- {
			}
			say(s[:len(s)-k])
			d.held = s[len(s)-k:]
			return
		}
		say(s[:i])
		s = s[i:]
		name, args, n := textCall(s)
		switch {
		case n == 0 && len(s) < maxHeld: // not all here yet
			d.held = s
			return
		case n <= 0: // not a call
			say(s[:len(callMarker)])
			s = s[len(callMarker):]
		default:
			d.tools = true
			emit(Event{Kind: KToolStart, ID: "call_" + newID(), Name: name})
			emit(Event{Kind: KToolArgs, Text: string(args)})
			s = s[n:]
		}
	}
}

// flush passes held text on as text: what comes next isn't more of it.
func (d *codeAssistDecoder) flush(emit func(Event)) {
	if d.held != "" {
		emit(Event{Kind: KText, Text: d.held})
		d.held = ""
	}
}

// ctrl46 quotes a string in the calls Gemini writes out as text.
const ctrl46 = "<ctrl46>"

// textCall reads a call written out as text at the start of s,
// call:default_api:<tool>{<args>}: its tool, its arguments as JSON and its
// length; a length of 0 where s may yet be one and isn't all here, -1
// where it isn't one.
func textCall(s string) (string, json.RawMessage, int) {
	j := len(callMarker)
	for j < len(s) && isIdent(s[j]) {
		j++
	}
	if j == len(s) {
		return "", nil, 0
	}
	name := s[len(callMarker):j]
	if name == "" || s[j] != '{' {
		return "", nil, -1
	}
	end := closeBrace(s, j)
	if end < 0 {
		return "", nil, 0
	}
	args, ok := textArgs(s[j+1 : end])
	if !ok {
		return "", nil, -1
	}
	return name, args, end + 1
}

func isIdent(c byte) bool {
	return c == '_' || c == '-' || c == '.' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// closeBrace is where the brace open at s[i] closes, with braces inside
// <ctrl46> quotes left out; -1 where it doesn't in s.
func closeBrace(s string, i int) int {
	depth := 0
	for i < len(s) {
		if strings.HasPrefix(s[i:], ctrl46) {
			k := strings.Index(s[i+len(ctrl46):], ctrl46)
			if k < 0 {
				return -1
			}
			i += 2*len(ctrl46) + k
			continue
		}
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// textArgs makes a written-out call's arguments a JSON object. They come
// as JSON's own members or as key:value pairs, the value quoted with
// <ctrl46>, JSON, or bare text running to the next ",key:" or the end.
func textArgs(body string) (json.RawMessage, bool) {
	body = strings.TrimSpace(body)
	if body == "" {
		return json.RawMessage("{}"), true
	}
	if obj := "{" + body + "}"; json.Valid([]byte(obj)) {
		return json.RawMessage(obj), true
	}
	var b strings.Builder
	b.WriteByte('{')
	for first := true; body != ""; first = false {
		k := 0
		for k < len(body) && isIdent(body[k]) {
			k++
		}
		if k == 0 || k == len(body) || body[k] != ':' {
			return nil, false
		}
		key, _ := json.Marshal(body[:k])
		body = body[k+1:]
		var val []byte
		if rest, ok := strings.CutPrefix(body, ctrl46); ok {
			e := strings.Index(rest, ctrl46)
			if e < 0 {
				return nil, false
			}
			val, _ = json.Marshal(rest[:e])
			body = strings.TrimLeft(rest[e+len(ctrl46):], " ")
			if body != "" {
				if body[0] != ',' {
					return nil, false
				}
				body = strings.TrimLeft(body[1:], " ")
			}
		} else {
			e := nextKey(body)
			v := strings.TrimSpace(body[:e])
			if json.Valid([]byte(v)) {
				val = []byte(v)
			} else {
				val, _ = json.Marshal(v)
			}
			body = body[e:]
			if body != "" {
				body = strings.TrimLeft(body[1:], " ")
			}
		}
		if !first {
			b.WriteByte(',')
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
	}
	b.WriteByte('}')
	return json.RawMessage(b.String()), true
}

// nextKey is where a bare value ends: at the "," of the next ",key:" outside
// brackets, or the end.
func nextKey(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth != 0 {
				continue
			}
			k := i + 1
			for k < len(s) && s[k] == ' ' {
				k++
			}
			start := k
			for k < len(s) && isIdent(s[k]) {
				k++
			}
			if k > start && k < len(s) && s[k] == ':' {
				return i
			}
		}
	}
	return len(s)
}

type geminiChunk struct {
	Candidates []struct {
		Content struct {
			Parts []gPart `json:"parts"`
		} `json:"content"`
		FinishReason      string `json:"finishReason"`
		FinishMessage     string `json:"finishMessage"`
		GroundingMetadata *struct {
			WebSearchQueries []string `json:"webSearchQueries"`
			GroundingChunks  []struct {
				Web *struct {
					Title string `json:"title"`
					URI   string `json:"uri"`
				} `json:"web"`
			} `json:"groundingChunks"`
		} `json:"groundingMetadata"`
	} `json:"candidates"`
	UsageMetadata *struct {
		Prompt      int    `json:"promptTokenCount"`
		Candidates  int    `json:"candidatesTokenCount"`
		Thoughts    int    `json:"thoughtsTokenCount"`
		Cached      int    `json:"cachedContentTokenCount"`
		ServiceTier string `json:"serviceTier"`
	} `json:"usageMetadata"`
	ModelVersion string `json:"modelVersion"`
	ResponseID   string `json:"responseId"`
}

func stopFromGemini(s string) string {
	switch s {
	case "MAX_TOKENS":
		return "length"
	case "STOP", "FINISH_REASON_UNSPECIFIED", "OTHER":
		return "stop"
	case "MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL":
		return "stop"
	}
	// SAFETY, RECITATION, BLOCKLIST, PROHIBITED_CONTENT, SPII, ...
	return "filter"
}
