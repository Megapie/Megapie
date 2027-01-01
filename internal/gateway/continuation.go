package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"

	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yetone/magpie/internal/provider"
)

// errStreamCut ends a reply's read once its error event is in hand,
// without waiting on a vendor that keeps the connection open after it.
var errStreamCut = errors.New("stream cut mid-reply")

// errEndedShort is a stream that ended, its connection closed cleanly,
// before it said its reply had — an Anthropic one with no stop_reason and
// no message_stop, a Responses one with no response.completed: the same
// two the passthrough tells apart. A Chat stream may end without [DONE]
// and be whole, so one is only where its vendor always says its end
// (saysItsEnd), inside a call's arguments (chatTail.midCall), or for a
// reader that takes nothing but a whole reply (wantsWhole).
var errEndedShort = errors.New("the reply ended before it was complete")

// errDoneSaid ends a reply's read at the [DONE] a Chat upstream says its
// reply over with: the reply is whole by its protocol, its usage in the
// chunks before it, and a vendor that holds the connection after it — a
// relay slow to hang up (#5936) — kept the client waiting on the
// translated reply's end, said only when the reading gave up, until the
// client gave up first.
var errDoneSaid = errors.New("the stream said its reply over")

// endsAtProbeCap says whether a reply that stopped short of its end, its
// connection closed cleanly, is taken as one that ended at its length:
// the request capped it at a short probe's worth (cutVoidTokens) and the
// reply spent some of it, thinking or saying something. A vendor that
// ends a reply at max_tokens with no closing event looks the same as one
// that cut it, and a reply asked for 16 tokens that thought them all is
// what such an ending most likely is: Open Design's glm-5.3-flash always
// thinks, spent a model test's 16 tokens on it and ended after
// content_block_stop, with no message_delta or message_stop, so every
// plain test of it through a remote magpie was a 502 waited out through
// the patience (plugins#827). A larger reply that ends so is still a cut,
// and so is a Gemini or Code Assist one of any size: Gemini ends every
// reply with its finishReason, MAX_TOKENS included, so one without it was
// cut (vertexCut, asked for 256, TestGeminiUpstreamEndedShort).
func endsAtProbeCap(proto provider.Protocol, capped int, spent bool) bool {
	return (proto == provider.Anthropic || proto == provider.Responses) &&
		spent && capped > 0 && capped <= cutVoidTokens
}

// spends says whether an event spent some of a reply's tokens: text,
// a call, reasoning, a search or an image.
func spends(ev Event) bool {
	switch ev.Kind {
	case KThink, KSealed:
		return true
	}
	return saysSomething(ev)
}

// geminiEnds says whether a Gemini chunk ends the reply, as replyEnds
// does for events that name their type. Gemini's and Code Assist's chunks
// name none and there is no [DONE]: the last one is the one whose
// candidate carries a finishReason (Code Assist's wrap theirs in a
// response). usageMetadata is no end: Vertex AI sends it on every chunk
// ({"trafficType":"ON_DEMAND"} until the last, vertexThought), so a
// stream cut after any of them would read as whole. A chunk with no
// candidate at all — usage alone, or a prompt blocked — ends it too: such
// a reply said nothing, and is the empty reply's to answer (#667), not a
// cut one's.
func geminiEnds(data []byte) bool {
	if !bodyHas(data, `"finishReason"`) && bodyHas(data, `"candidates"`) {
		return false
	}
	type chunk struct {
		Candidates []struct {
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	var ch struct {
		chunk
		Response *chunk `json:"response"`
	}
	if json.Unmarshal(data, &ch) != nil {
		return false
	}
	c := ch.chunk
	if ch.Response != nil {
		c = *ch.Response
	}
	if len(c.Candidates) == 0 {
		return true
	}
	for _, cand := range c.Candidates {
		if cand.FinishReason != "" {
			return true
		}
	}
	return false
}

// geminiKin is an upstream whose chunks the Gemini decoder reads: Gemini
// (a custom provider's Gemini URL, Vertex AI, Factory's generate route)
// and Code Assist.
func geminiKin(actual provider.Protocol) bool {
	return actual == provider.Gemini || actual == provider.CodeAssist
}

// commandCodeHost is Command Code's API, whose every whole reply carries
// a finish_reason: 665 requests in a reporter's day, 624 ended with one,
// and the 20 that didn't were turns its slow starts lost to a killed
// worker, each a 200 with no stop its client read as "Stream ended
// without finish_reason" (esp32gallery on #2471).
const commandCodeHost = "api.commandcode.ai"

// saysItsEnd tells whether every whole reply of p in proto, serving model,
// says it ended, so a stream that stops short of that is a reply cut
// short: Anthropic's message_stop, Responses' response.completed, a
// Gemini candidate's finishReason (#1643, #1644), and a finish_reason from
// Gemini's OpenAI-compatible API (geminiCompat). That one sends a whole
// function call in one chunk and its finish_reason in the next; an
// upstream that hung up between the two ended the reply with no end, and
// a strict client (Pi: "Stream ended without finish_reason") threw the
// call away, while a lenient one took the turn as over (Linka on
// Discord). When the last chunk counted the reply's usage, which that API
// sends only once its generation is done, only the finish_reason was lost
// and it is filled in (chatTail); without it the cut is said as one.
// Command Code's is the same kind, its killed workers leaving the turn
// with no closing chunk at all (esp32gallery on #2471). Other Chat APIs
// may end a whole reply with neither a finish_reason nor [DONE], so only
// a failed read, or an end inside a call's arguments, is a cut there.
func saysItsEnd(p provider.Provider, proto provider.Protocol, model string) bool {
	switch {
	case proto == provider.Anthropic, proto == provider.Responses, geminiKin(proto):
		return true
	case proto == provider.Chat:
		return geminiCompat(p.VendorHost(), model) || p.VendorHost() == commandCodeHost
	}
	return false
}

// chatTail follows a Chat stream's chunks for a Gemini OpenAI-compatible
// reply that ended without its finish_reason (saysItsEnd): whether its
// last chunk counted the usage and whether it made calls. A reply asked
// whole is read through it too, for whether it said anything (said), and
// a stream for whether it carried anything at all (void).
type chatTail struct {
	usage, hasUsage, calls, text, thought bool
	args                                  []chatTailArgs // each call's
	// chunk, choice and call are where see decodes each chunk, each of its
	// choices and each piece of a call: one of each for the stream, not one
	// on the heap a chunk
	chunk  chatTailChunk
	choice chatTailChoice
	call   chatTailCall
}

// chatTailArgs is where a call's arguments stand in their JSON. A call is
// the one its choice gives at its index, as the chunks name them: the
// pieces of two calls may come by turns.
type chatTailArgs struct {
	choice, index string
	at            jsonWhole
}

// chatTailChunk is a Chat chunk as see reads it. Its choices are read one
// at a time into chatTail.choice: decoded as a slice, each chunk's
// choices took an array of their own, one allocation for every chunk of
// every Chat reply.
type chatTailChunk struct {
	Choices json.RawMessage `json:"choices"`
	Usage   *cUsage         `json:"usage"`
}

type chatTailCall struct {
	Index    json.RawMessage `json:"index"`
	Function struct {
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type chatTailChoice struct {
	Index json.RawMessage `json:"index"`
	Delta struct {
		Content          string            `json:"content"`
		Refusal          string            `json:"refusal"`
		ToolCalls        []json.RawMessage `json:"tool_calls"`
		FunctionCall     json.RawMessage   `json:"function_call"`
		ReasoningContent json.RawMessage   `json:"reasoning_content"`
		Reasoning        json.RawMessage   `json:"reasoning"`
		ReasoningText    json.RawMessage   `json:"reasoning_text"`
		ReasoningDetails []json.RawMessage `json:"reasoning_details"`
	} `json:"delta"`
	Message struct {
		Content          string            `json:"content"`
		Refusal          string            `json:"refusal"`
		ToolCalls        []json.RawMessage `json:"tool_calls"`
		FunctionCall     json.RawMessage   `json:"function_call"`
		ReasoningContent json.RawMessage   `json:"reasoning_content"`
		Reasoning        json.RawMessage   `json:"reasoning"`
		ReasoningText    json.RawMessage   `json:"reasoning_text"`
		ReasoningDetails []json.RawMessage `json:"reasoning_details"`
	} `json:"message"`
}

func (t *chatTail) see(data []byte) {
	v, c := &t.chunk, &t.choice
	*v = chatTailChunk{}
	// every chunk of every Chat reply is read here, and only whether each
	// value is there is kept: its text is not copied (decodeJSONFacts)
	// and nothing of it is kept past the chunk: its values are views of
	// the stream's buffer
	defer func() { *v, *c, t.call = chatTailChunk{}, chatTailChoice{}, chatTailCall{} }()
	if err := decodeJSONIn(data, v, shareText|byValue); err != nil && err != errLeftOut {
		return // [DONE], or nothing to read
	}
	if ch := v.Choices; len(ch) > 0 && ch[0] == '[' {
		eachElement(ch, func(el []byte) bool {
			*c = chatTailChoice{}
			decodePart(el, c, shareText|byValue) // what isn't a choice tells nothing
			d, m := &c.Delta, &c.Message
			t.calls = t.calls || len(d.ToolCalls) > 0 || rawSays(d.FunctionCall) || len(m.ToolCalls) > 0 || rawSays(m.FunctionCall)
			t.text = t.text || d.Content != "" || d.Refusal != "" || m.Content != "" || m.Refusal != ""
			t.thought = t.thought ||
				rawSays(d.ReasoningContent) || rawSays(d.Reasoning) || rawSays(d.ReasoningText) || len(d.ReasoningDetails) > 0 ||
				rawSays(m.ReasoningContent) || rawSays(m.Reasoning) || rawSays(m.ReasoningText) || len(m.ReasoningDetails) > 0
			for i, piece := range d.ToolCalls {
				t.follow(c.Index, i, piece)
			}
			return true
		})
	}
	t.usage = v.Usage != nil && (v.Usage.PromptTokens > 0 || v.Usage.CompletionTokens > 0)
	t.hasUsage = t.hasUsage || t.usage
}

// follow reads a piece of a call, the i-th of its chunk's: its call is the
// one of its index, or of its place where it names none, as the decoder has
// it (chatDecoder.toolCall).
func (t *chatTail) follow(choice json.RawMessage, i int, piece json.RawMessage) {
	p := &t.call
	*p = chatTailCall{}
	if decodePart(piece, p, shareText) != nil {
		return
	}
	args, ok := unquoteJSON(p.Function.Arguments)
	if !ok {
		args = string(rArgsOf(p.Function.Arguments))
	}
	if args == "" {
		return
	}
	of, _ := chatChoiceIndex(choice)
	index, ok := chatChoiceIndex(p.Index)
	if !ok {
		index = strconv.Itoa(i)
	}
	at := slices.IndexFunc(t.args, func(a chatTailArgs) bool { return a.choice == of && a.index == index })
	if at < 0 {
		at = len(t.args)
		t.args = append(t.args, chatTailArgs{choice: of, index: index})
	}
	t.args[at].at.feed(args)
}

// midCall tells whether a call's arguments have begun and not ended: a
// reply that stops there was cut, whatever its API leaves unsaid.
func (t chatTail) midCall() bool {
	return slices.ContainsFunc(t.args, func(a chatTailArgs) bool { return a.at.depth > 0 || a.at.str })
}

// rawSays tells whether a JSON value carries something: not left out,
// null or an empty string.
func rawSays(raw json.RawMessage) bool {
	s := string(bytes.TrimSpace(raw))
	return s != "" && s != "null" && s != `""`
}

// void tells whether a stream carried nothing at all: no text, no call,
// no reasoning. One that also never gave a finish_reason is no reply,
// only its usage frame and [DONE] (Copilot's gemini-4-hydrogen,
// @yuushabu_buyinn on X: dsh said "Stream ended without finish_reason"),
// and fails as an empty reply (emptyReply), relayed as translated.
func (t chatTail) void() bool {
	return !t.text && !t.calls && !t.thought
}

// said tells whether the reply said anything an agent shows or acts on:
// text or a call. Thinking is not said (#2972): a reply that spent its
// whole budget on it said nothing.
func (t chatTail) said() bool {
	return t.text || t.calls
}

// finish is the finish_reason a reply that ended without one is given:
// Gemini's OpenAI-compatible API counts the usage only on the
// generation's last chunks, so a last chunk with it says the generation
// was done and only the chunk with its finish_reason was lost (Linka on
// Discord). Without it, or inside a call, "": the reply was cut.
func (t chatTail) finish() string {
	switch {
	case !t.usage || t.midCall():
		return ""
	case t.calls:
		return "tool_calls"
	}
	return "stop"
}

// finishChunk is the Chat chunk that ends a reply with finish_reason fin.
func finishChunk(fin string) []byte {
	return []byte(`{"choices":[{"delta":{},"finish_reason":"` + fin + `","index":0}],"object":"chat.completion.chunk"}`)
}

// replyRead reads one try's reply off its upstream's stream, and says how it
// ended: whole, failed, or cut short. Every route that translates a reply
// reads it by one, whether its client is streamed to (streamTranslated) or
// answered whole (translate), or is magpie itself (askTranslated).
type replyRead struct {
	p     provider.Provider
	proto provider.Protocol // the API it was asked on
	model string
	limit int // the reply limit it was asked with
	dec   func(data string, emit func(Event)) error
	see   func(Event)
	u     *Usage

	tail   chatTail    // what a Chat reply carried
	found  searchTally // the searches it ran by itself
	ended  bool        // the upstream said its reply ended
	failed bool        // or that it failed
	spent  bool        // it spent some of its tokens (endsAtProbeCap)
}

// newReplyRead reads a reply of p's model asked on proto: dec reads its
// events, see is given them, and u what they say beside the reply's words.
func newReplyRead(p provider.Provider, proto provider.Protocol, model string, limit int, dec func(string, func(Event)) error, see func(Event), u *Usage) *replyRead {
	r := &replyRead{p: p, proto: proto, model: model, limit: limit, dec: dec, u: u}
	r.see = func(ev Event) {
		r.spent = r.spent || spends(ev)
		r.failed = r.failed || ev.Kind == KError
		see(ev)
	}
	return r
}

// event reads one event of the stream, errDoneSaid when it is the upstream's
// last word: what comes after it, and how the connection closes, is nothing
// of the reply's.
func (r *replyRead) event(data string) error {
	b := eventBytes(data)
	if r.proto == provider.Chat {
		r.tail.see(b) // nothing of another API's is asked of it
	}
	r.found.see(r.proto, b)
	st := upstreamStop(b)
	r.u.add(Usage{Upstream: upstreamOf(b), Stop: st, Tier: upstreamTier(b), searches: r.found.count()})
	t := typeIn(r.proto, data)
	r.ended = r.ended || typeEnds(r.proto, t, data, st)
	if err := r.dec(data, r.see); err != nil {
		return err
	}
	if saidOver(r.proto, t, data) {
		return errDoneSaid
	}
	return nil
}

// over is how the reply ended, err being what its read stopped on: nil for
// one that is whole, that said it failed, or that its reader let go of
// (errStreamCut); errEndedShort for one whose stream closed before it said
// it was over.
//
// An Anthropic stream that just stops (no stop_reason, no message_stop) or a
// Responses one with no response.completed is a reply cut short: a relay's
// (蓝猫 on Discord) read as whole ended the agent's turn a few words in,
// with nothing to say why. A Gemini one is told by its finishReason
// (geminiEnds, #1643).
func (r *replyRead) over(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, errStreamCut):
		return nil
	case err != nil && !errors.Is(err, errDoneSaid):
		return err
	case r.ended, r.failed, ctx.Err() != nil:
		return nil
	case !saysItsEnd(r.p, r.proto, r.model):
		// a Chat reply that may be whole with nothing said of its end, but
		// not inside a call, nor for one who wants only a whole reply (a
		// summary to stand for the conversation it is of): there it is
		// whole once its vendor says so, by [DONE] too
		if r.tail.midCall() || err == nil && wantsWhole(ctx) && !r.tail.void() {
			return errEndedShort
		}
		// its decoder is told it is over, for the calls held to its end
		return r.dec("[DONE]", r.see)
	case r.proto == provider.Chat && r.tail.void() && r.tail.usage:
		// it carried nothing at all but counted its usage: an empty
		// reply (chatTail.void), not a cut one, nor one whose
		// finish_reason alone was lost
		return nil
	}
	if fin := r.tail.finish(); r.proto == provider.Chat && fin != "" {
		// Gemini's OpenAI-compatible API lost only the finish_reason
		// after its generation was done (chatTail)
		r.u.add(Usage{Stop: fin})
		return r.dec(string(finishChunk(fin)), r.see)
	}
	if endsAtProbeCap(r.proto, r.limit, r.spent) {
		// a short probe's reply that stopped at its own small limit with
		// no end said (plugins#827): ended at its length, as the vendor
		// should have said
		r.u.add(Usage{Stop: "length"})
		r.see(Event{Kind: KStop, Stop: "length"})
		return nil
	}
	return errEndedShort
}

func (s *Server) streamTranslated(w http.ResponseWriter, r *http.Request, p provider.Provider, from, to provider.Protocol, request *Request, model string, zen *zenReply, u *Usage) (int, string) {
	sw := newSSEWriter(w)
	sw.member = memberWriterOf(r)
	request.toldTo(r, p)
	enc := encoder(from, sw, request, u)
	var failed, failedType string
	var errNamed int
	var lastStop Event
	var this Usage
	var spoke, errSent, summaryUpstream bool
	emit := func(ev Event) {
		if errSent {
			return
		}
		spoke = spoke || saysSomething(ev)
		switch ev.Kind {
		case KThink, KSealed:
			if h, ok := w.(*holdWriter); ok {
				h.mu.Lock()
				// the client's thinking block or reasoning item is the
				// translator's, opened at the upstream's first reasoning
				// event, not as the model began to think: whether the
				// stream showed the reasoning being written is told by
				// what the upstream sent (unseenReasoning)
				h.first.translated = true
				h.first.sealed = h.first.sealed || ev.Kind == KSealed && !h.first.upThought
				h.first.upThought = true
				if ev.Kind == KSealed || summaryUpstream {
					h.first.hidden = true
					h.first.summarized = h.first.summarized || ev.Kind == KThink
				}
				h.mu.Unlock()
			}
		case KError:
			failed, failedType = ev.Text, ev.ErrType
			errNamed = ev.Status
			errSent = true
		case KStart:
			this = ev.Usage
			u.add(ev.Usage)
			u.add(Usage{Served: ev.Model}) // the model the vendor says answered
		case KUsage:
			this.add(ev.Usage)
			ev.Usage = ev.Usage.carryUpdate(this, Usage{})
			u.add(ev.Usage)
		case KStop:
			lastStop = ev
			return
		}
		enc.event(ev)
	}
	see := zenSee(zen, emit)
	alive := func() {
		// the provider's keepalives aren't events to translate: while it
		// is heard from, the client hears from magpie (#436)
		if failed == "" && sw.quiet() >= keepaliveGap {
			enc.keepalive()
		}
	}

	res, err := s.forwardTranslated(r.Context(), p, to, request, model, r.Header)
	if err != nil {
		return writeForwardError(w, from, p, err)
	}
	defer res.Body.Close()
	if to == provider.Gemini || to == provider.CodeAssist {
		request.Free = nil
	}
	u.RequestID = requestID(res.Header)
	if res.StatusCode >= 400 {
		return passError(w, p, from, to, res, u)
	}
	summaryUpstream = to == provider.Responses || to == provider.Gemini || to == provider.CodeAssist
	rd, sse := eventStream(res)
	if !sse {
		b, _ := io.ReadAll(io.LimitReader(rd, 1<<20))
		failed = p.Name + " " + didNotStream + ": " + provider.APIError(b, "unexpected reply")
		return writeError(w, from, 502, failed), failed
	}
	dec := carryReasoning(decoderFor(p, to, request), from, to)
	reply := newReplyRead(p, to, model, request.MaxTokens, dec, see, u)
	// the client is kept alive while the upstream says
	// nothing at all, its first event yet to come too: the
	// upstream's 200 is in, and a holdWriter holds what is
	// written for another candidate to answer still
	var wmu sync.Mutex
	heard, stopKeep := keepThroughSilence(keepaliveEvery, &wmu, func() {
		if failed == "" && sw.quiet() >= keepaliveEvery/2 {
			enc.keepalive()
		}
	})
	serr := readSSEAlive(rd, func(_, data string) error {
		wmu.Lock()
		defer wmu.Unlock()
		heard()
		if err := reply.event(data); err != nil {
			return err
		}
		if errSent {
			return errStreamCut
		}
		return nil
	}, func() {
		wmu.Lock()
		defer wmu.Unlock()
		heard()
		alive()
	})
	stopKeep()

	serr = reply.over(r.Context(), serr)
	if serr == nil && !errSent {
		stop, voids := lastStop.Stop, cutVoidAt(to)
		if !spoke && answersNothing(stop) && (emptyFails(to) || repliesCounted(to) && uncounted(this) || voids && stop == "" || chatThoughtEmpty(to, reply.tail.thought, reply.tail.hasUsage, stop)) {

			failed = emptyReplyFailed(p.Name, this)
		} else if voids && cutVoid(stop, !spoke, this.Output, request.MaxTokens) {
			failed = cutVoidFailed(p.Name, request.MaxTokens, 0)
		} else {
			if lastStop.Kind == KStop {
				enc.event(lastStop)
			}
			if zen != nil {
				zen.end(enc.event)
			}
			if u.searches > 0 {
				enc.event(Event{Kind: KUsage, Usage: Usage{searches: u.searches}})
			}
			enc.finish()
			return 200, ""

		}
	}
	if serr != nil && !errSent {
		// the upstream died mid-reply: say so in the client's own
		// protocol instead of finishing as if all went well
		failed = cutMidReply(p.Name, serr)
		if errors.Is(serr, errEndedShort) {
			failed = p.Name + ": " + errEndedShort.Error()
		}
	}
	if failed != "" && failedType != "" {
		u.ErrType = failedType
	}
	if errNamed >= 400 && errNamed < 600 && (serr == nil || errSent) {

		noteSaidStatus(w, errNamed)
	}
	if !errSent {
		enc.event(Event{Kind: KError, Text: failed})
	}
	if sw.answered != 0 {
		// a Gemini client answered the error's status, nothing of the
		// stream begun (geminiEncoder): booked by the error object it
		// was told, as the same error said in the stream was (the
		// holdWriter's frame, call.Error), so an insufficient_quota
		// still fails as out of credit, not as a rate limit by its
		// message alone
		return sw.answered, nameOnce(p, cmp.Or(sw.answeredSaid, failed))
	}
	return 200, failed
}

// saidOver reports whether an upstream event, of type t (typeIn), is its
// protocol's own last word on a reply that went well: Chat's [DONE],
// Anthropic's message_stop, Responses' completed, incomplete or failed. A
// relay that holds the connection after it must not hold the translated
// reply's end (#5936).
func saidOver(proto provider.Protocol, t, data string) bool {
	switch proto {
	case provider.Chat:
		return strings.TrimSpace(data) == "[DONE]"
	case provider.Anthropic:
		return t == "message_stop"
	case provider.Responses:
		switch t {
		case "response.completed", "response.incomplete", "response.failed":
			return true
		}
	}
	return false
}
