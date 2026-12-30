package gateway

import (
	"bytes"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/shelf"
)

// An assistant message in a Responses reply says its phase, as OpenAI's
// own models' do: "commentary" for what the model said on the way (before
// a call), "final_answer" for the answer that ends the turn. Codex folds a
// finished turn's commentary and calls under "Worked for …" and leaves the
// final answer out, and reads a message with no phase as an answer, so a
// model magpie translates had every progress line left unfolded (#2437).
//
// A message's phase is known only from what comes after it: a call, a
// search or another message makes it commentary; the reply ending with
// nothing but reasoning after it makes it the final answer. A reply cut
// short (incomplete, failed, cut mid-stream) guesses no final answer, and
// a phase the upstream wrote is kept.

const (
	phaseCommentary = "commentary"
	phaseFinal      = "final_answer"
)

// heldMost is how many events may wait behind a message whose phase isn't
// known yet; past it they go on, and the message without a phase.
const heldMost = 512

// unphased reports whether an output item is an assistant message with no
// phase of its own.
func unphased(it map[string]any) bool {
	if it == nil || it["type"] != "message" {
		return false
	}
	if r, ok := it["role"]; ok && r != "assistant" {
		return false
	}
	p, _ := it["phase"].(string)
	return p == ""
}

// anyUnphased reports whether a reply's output has an item unphased
// would give a phase, read in place: a reply whose messages all have one
// (OpenAI's own) goes as it came without being decoded whole.
func anyUnphased(output gjson.Result) bool {
	if !output.IsArray() {
		return false
	}
	found := false
	output.ForEach(func(_, it gjson.Result) bool {
		typ, role, phase := it.Get("type"), it.Get("role"), it.Get("phase")
		if typ.Type != gjson.String || typ.Str != "message" {
			return true
		}
		if role.Exists() && (role.Type != gjson.String || role.Str != "assistant") {
			return true
		}
		found = phase.Type != gjson.String || phase.Str == ""
		return !found
	})
	return found
}

// Only a completed reply ends with a final answer. Trailing reasoning
// does not change which message ended the turn.
func phaseOutput(output []any, done bool) {
	last := true
	for _, it := range slices.Backward(output) {
		m, _ := it.(map[string]any)
		if m == nil || m["type"] == "reasoning" {
			continue
		}
		givePhase(m, last, done)
		last = false
	}
}

func givePhase(m map[string]any, last, done bool) bool {
	if !unphased(m) || last && !done {
		return false
	}
	if last {
		m["phase"] = phaseFinal
	} else {
		m["phase"] = phaseCommentary
	}
	return true
}

// phaseTidy gives, in a relayed Responses reply, its assistant messages a
// phase where the upstream wrote none, and their output_text parts the
// annotations list an upstream left out (output_text_shape.go). In a stream a message's
// output_item.done waits, with what comes after it, until the next item
// that isn't reasoning (commentary) or the reply's end (final answer); a
// reply that isn't a stream is held whole and gone through at the end.
// An item can be added before the message before it is done (Grok adds a
// call while its message still streams, and ends the call first), so a
// message is commentary at once when an item after it was added already.
type phaseTidy struct {
	buf  stageBuf
	held [][]byte // events waiting on the first's message's phase
	// heldAt is where the held message is in the reply
	heldAt place
	// added is every item added so far that isn't reasoning, in order
	added []place
}

// place is where an output item is in a reply: its output_index (-1
// when its event gave none) and its id.
type place struct {
	index int64
	id    string
}

func placeOf(data []byte) place {
	at := place{index: -1, id: strings.Clone(topView(data, "item").Get("id").String())}
	if i := topGet(data, "output_index"); i.Type == gjson.Number {
		at.index = i.Int()
	}
	return at
}

// before reports whether the item at a comes before the item at b in the
// reply: by output_index where both have one, else by which was added
// first. ok is false when neither says.
func (t *phaseTidy) before(a, b place) (yes, ok bool) {
	if a.index >= 0 && b.index >= 0 {
		return a.index < b.index, true
	}
	ai, bi := -1, -1
	for i, at := range t.added {
		if a.id != "" && at.id == a.id && ai < 0 {
			ai = i
		}
		if b.id != "" && at.id == b.id && bi < 0 {
			bi = i
		}
	}
	if ai < 0 || bi < 0 {
		return false, false
	}
	return ai < bi, true
}

// addedAfter reports whether an item that isn't reasoning, after the
// message at msg in the reply, was added already: the message is then
// commentary, whatever comes after its done.
func (t *phaseTidy) addedAfter(msg place) bool {
	for _, at := range t.added {
		if msg.id != "" && at.id == msg.id {
			continue
		}
		if yes, ok := t.before(msg, at); ok && yes {
			return true
		}
	}
	return false
}

func (t *phaseTidy) write(b []byte) []byte {
	return t.buf.writeEvents(b, t.event)
}

// A relay consumes each stage's output before the next upstream read.
// Complete frames can refer to the input. A split frame is assembled in
// the stage's own arrays, alternating them to keep the last view intact.
type stageBuf struct {
	b     []byte
	gone  int    // b's first gone bytes went on, as a view
	seen  int    // how many of the bytes after them no event ends in (writeEvents)
	spare []byte // the array views were given from before b's
	// b's and spare's arrays when take gave what was held, for free
	taken, takenSpare []byte
	set               *stageSet // a finished stage's arrays, for this one's
}

// stageSet is the arrays one finished stage held, largest first, for the
// next reply's stage to take together.
type stageSet struct {
	a [4][]byte
}

// stageSets are the sets finished replies' stages held, for the next
// reply's: each stage grew two arrays afresh for every reply, doubling to
// the size of a read (~110 KB a stage, BenchmarkScratchLongStream). Not a
// sync.Pool: what one P put first sits in that P's private slot, where a
// reply's goroutine moved to another P never finds it, and half of long
// replies grew ~82 KB again (#10159). As a sync.Pool's, what isn't taken
// again goes at the second collection after it was given back: no reply's
// arrays are held for good.
var stageSets struct {
	mu        sync.Mutex
	sets, old []*stageSet // given back since the last collection, and before it
	armed     bool        // a collection's end is watched
}

// stageSetsMost is the most sets held: some ten long replies at once.
const stageSetsMost = 32

func takeStageSet() *stageSet {
	l := &stageSets
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, from := range [...]*[]*stageSet{&l.sets, &l.old} {
		if n := len(*from); n > 0 {
			set := (*from)[n-1]
			(*from)[n-1] = nil
			*from = (*from)[:n-1]
			return set
		}
	}
	return nil
}

func keepStageSet(set *stageSet) {
	l := &stageSets
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sets) >= stageSetsMost {
		return
	}
	for len(l.sets)+len(l.old) >= stageSetsMost && len(l.old) > 0 {
		n := len(l.old) - 1
		l.old[n] = nil
		l.old = l.old[:n]
	}
	l.sets = append(l.sets, set)
	if !l.armed {
		l.armed = true
		afterStageGC()
	}
}

// afterStageGC ages the sets at the end of the next collection: those
// given back before it go, those given back since are old.
func afterStageGC() {
	type tick struct{ _ *byte } // a pointer keeps it off the tiny allocator
	runtime.SetFinalizer(&tick{}, func(*tick) {
		l := &stageSets
		l.mu.Lock()
		defer l.mu.Unlock()
		clear(l.old)
		l.old, l.sets = l.sets, l.old[:0]
		if l.armed = len(l.old) > 0; l.armed {
			afterStageGC()
		}
	})
}

// stageArrayMost is the largest array kept for another reply: a stage
// holding a reply asked whole grows to that reply's size. stageArrayLeast
// is the smallest: a short reply's array would only grow again in a long
// one's stage, the long one's own array never kept.
const (
	stageArrayLeast = 16 << 10
	stageArrayMost  = 256 << 10
)

// stageStart is what a stage with no array left to take starts in: room
// for the few events a short reply's stage holds at once, which each of
// them grew afresh from nothing, a doubling at a time. They are kept apart
// from the sets, so none is in a long reply's way.
const stageStart = 4 << 10

var stageStarts = shelf.Of[[stageStart]byte]{New: func() *[stageStart]byte { return new([stageStart]byte) }}

// array is the largest array left in the stage's set, the set taken from
// the pool when the stage first needs one; when none is left a start, if
// the n bytes to be held fit in one, else nil.
func (s *stageBuf) array(n int) []byte {
	if s.set == nil {
		s.set = takeStageSet()
	}
	if s.set != nil {
		for i, a := range s.set.a {
			if a != nil {
				s.set.a[i] = nil
				return a
			}
		}
	}
	if n > stageStart {
		return nil
	}
	return stageStarts.Get()[:0]
}

// add puts p after what is held, and is what is held.
func (s *stageBuf) add(p []byte) []byte {
	var tail []byte
	if s.gone > 0 {
		tail = s.b[s.gone:]
		s.b, s.spare, s.gone = s.spare, s.b[:0], 0
	}
	if s.b == nil {
		s.b = s.array(len(tail) + len(p))
	}
	s.b = appendReply(s.b, tail)
	s.b = appendReply(s.b, p)
	return s.b
}

// give is the first n bytes of what is held, gone on.
func (s *stageBuf) give(n int) []byte {
	v := s.b[s.gone : s.gone+n : s.gone+n]
	s.gone += n
	s.seen = max(0, s.seen-n)
	return v
}

// take is what is held, the stage done with it. Its arrays stay the
// stage's until free, for what take gives, and what was given before it,
// is read after.
func (s *stageBuf) take() []byte {
	b := s.b[s.gone:]
	if s.taken == nil && s.takenSpare == nil {
		s.taken, s.takenSpare = s.b, s.spare
	}
	s.b, s.spare, s.gone, s.seen = nil, nil, 0, 0
	return b
}

// free gives the stage's arrays to the next reply's stage, as one set,
// once nothing it gave on is read again: the reply is over and its writes
// copied out.
func (s *stageBuf) free() {
	set := s.set
	var keep [4][]byte
	n := 0
	for _, a := range [...][]byte{s.b, s.spare, s.taken, s.takenSpare} {
		if c := cap(a); c >= stageArrayLeast && c <= stageArrayMost {
			keep[n] = a[:0]
			n++
		} else if c == stageStart {
			stageStarts.Put((*[stageStart]byte)(a[:stageStart]))
		}
	}
	if set != nil {
		// arrays the stage didn't take are still the set's, and kept
		for _, a := range set.a {
			if a != nil && n < len(keep) {
				keep[n] = a
				n++
			}
		}
	}
	*s = stageBuf{}
	if n == 0 {
		return // the set, if any, goes: a stage would take it for nothing
	}
	slices.SortFunc(keep[:n], func(x, y []byte) int { return cap(y) - cap(x) })
	if set == nil {
		set = new(stageSet)
	}
	set.a = keep
	keepStageSet(set)
}

func (s *stageBuf) input(b []byte) []byte {
	if len(s.b) > s.gone {
		return s.add(b)
	}
	return b
}

// split gives the complete prefix to the next stage and owns the tail
// before the caller reuses its read buffer.
func (s *stageBuf) split(b []byte, n int) []byte {
	if len(s.b) > s.gone {
		return s.give(n)
	}
	if n < len(b) {
		s.add(b[n:])
	}
	return b[:n:n]
}

func (s *stageBuf) writeEvents(b []byte, event func([]byte) []byte) []byte {
	held := s.input(b)
	if len(held) == 0 {
		return nil
	}
	at, seen := 0, s.seen
	var built []byte
	for {
		n := eventEndFrom(held[at:], seen)
		if n < 0 {
			break
		}
		seen = 0
		ev := held[at : at+n : at+n]
		r := event(ev)
		if built == nil && sameBytes(r, ev) {
			at += n
			continue
		}
		if built == nil {
			built = append(make([]byte, 0, len(held)), held[:at]...)
		}
		built = append(built, r...)
		at += n
	}
	v := s.split(held, at)
	s.seen = eventUnended(held[at:])
	if built != nil {
		return built
	}
	if at == 0 {
		return nil
	}
	return v
}

func (s *stageBuf) writeLines(b []byte, lines func([]byte) []byte) []byte {
	held := s.input(b)
	if len(held) == 0 {
		return nil
	}
	n := lineEnded(held, len(b)) + 1
	complete := s.split(held, n)
	if n == 0 {
		return nil
	}
	return lines(complete)
}

// lineEnded is where held's last newline is, or -1. Only its last n bytes
// are looked through, what this write added: a stage that sends on whole
// lines holds none before them.
func lineEnded(held []byte, n int) int {
	from := max(0, len(held)-n)
	if i := bytes.LastIndexByte(held[from:], '\n'); i >= 0 {
		return from + i
	}
	return -1
}

// lineEdits is a stage's lines with some of their data written anew: nil
// until a line changes, then the lines before it and every one after.
type lineEdits struct{ b []byte }

// same is line, gone on as it came.
func (e *lineEdits) same(line []byte) {
	if e.b != nil {
		e.b = append(e.b, line...)
	}
}

// data is the line at at in lines, its data now nb, ending in end.
func (e *lineEdits) data(lines []byte, at int, nb, end []byte) {
	if e.b == nil {
		e.b = append(make([]byte, 0, len(lines)+len(nb)), lines[:at]...)
	}
	e.b = append(append(append(e.b, "data: "...), nb...), end...)
}

// event is the line at at in lines, its SSE event name now name, ending in end.
func (e *lineEdits) event(lines []byte, at int, name string, end []byte) {
	if e.b == nil {
		e.b = append(make([]byte, 0, len(lines)+len(name)), lines[:at]...)
	}
	e.b = append(append(append(e.b, "event: "...), name...), end...)
}

// or is the lines written anew, or lines when none changed.
func (e *lineEdits) or(lines []byte) []byte {
	if e.b == nil {
		return lines
	}
	return e.b
}

// editLines shares unchanged lines with the stage until the first edit.
func editLines(b []byte, edit func([]byte) []byte) []byte {
	var out lineEdits
	for at := 0; at < len(b); {
		line := nextLine(b[at:])
		v := edit(line)
		if out.b == nil && !sameBytes(v, line) {
			out.b = append(make([]byte, 0, len(b)), b[:at]...)
		}
		out.same(v)
		at += len(line)
	}
	return out.or(b)
}

// nextLine is b's first line, with its newline, or all of b.
func nextLine(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[: i+1 : i+1]
	}
	return b
}

func (t *phaseTidy) flush() []byte {
	b := t.buf.take()
	// a stream that ended with a message still waiting: nothing says it
	// ended the turn, so it goes as it came
	out := t.release("")
	return append(out, b...)
}

// eventData is an event's data, joined as SSE joins it. An event of one
// data line, as nearly every upstream's is, gets ev's own bytes, so what
// it gives is only read.
func eventData(ev []byte) []byte {
	var data, first []byte
	n := 0
	for rest := ev; len(rest) > 0; {
		var line []byte
		line, rest, _ = bytes.Cut(rest, []byte("\n"))
		d, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:"))
		if !ok {
			continue
		}
		d = bytes.TrimPrefix(d, []byte(" "))
		switch n {
		case 0:
			first = d
		case 1:
			data = append(append(append([]byte(nil), first...), '\n'), d...)
		default:
			data = append(append(data, '\n'), d...)
		}
		n++
	}
	if n == 1 {
		return first
	}
	return data
}

// withData is ev with its data lines put back as data.
func withData(ev, data []byte) []byte {
	if bytes.IndexByte(data, '\n') >= 0 {
		// data of an event that came over several data lines (eventData
		// joined them): each stays a data line of its own
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\ndata: "))
	}
	var out []byte
	for rest := ev; len(rest) > 0; {
		line := nextLine(rest)
		rest = rest[len(line):]
		if !bytes.HasPrefix(line, []byte("data:")) {
			if out != nil {
				out = append(out, line...)
			}
			continue
		}
		if out == nil {
			prefix := ev[:len(ev)-len(rest)-len(line)]
			end := line[len(bytes.TrimRight(line, "\r\n")):]
			out = make([]byte, 0, len(prefix)+len("data: ")+len(data)+len(end)+len(rest))
			out = append(out, prefix...)
			out = append(out, "data: "...)
			out = append(out, data...)
			out = append(out, end...)
		}
	}
	if out == nil {
		return ev
	}
	return out
}

// eventTypeIn is an event's type read where it lies in data, for a
// reader that only compares it while data is there (phaseTidy.event):
// topGet's copy of it was one allocation every event of a relayed reply,
// most of what a Codex turn allocated on its way back.
func eventTypeIn(data []byte) string {
	if len(data) >= validMemoMin {
		return topView(data, "type").String()
	}
	return gjson.Get(bytesStr(data), "type").String()
}

func (t *phaseTidy) event(ev []byte) []byte {
	data := eventData(ev)
	typ := eventTypeIn(data)
	if nb, ok := annotatedEvent(typ, data); ok {
		ev, data = withData(ev, nb), nb
	}
	if t.held != nil {
		switch typ {
		case "response.output_item.added":
			if topView(data, "item").Get("type").String() == "reasoning" {
				return t.hold(ev)
			}
			return append(t.release(phaseCommentary), t.event(ev)...)
		case "response.output_item.done":
			if !unphasedDone(data) {
				break
			}
			// another message, added before the held one was done
			at := placeOf(data)
			if yes, ok := t.before(t.heldAt, at); ok && yes {
				return append(t.release(phaseCommentary), t.event(ev)...)
			}
			if yes, ok := t.before(at, t.heldAt); ok && yes {
				if nb, ok := phasedEvent(data, phaseCommentary); ok {
					ev = withData(ev, nb)
				}
			}
		case "response.completed":
			return append(t.release(phaseFinal), t.ended(ev, data, true)...)
		case "response.incomplete", "response.failed", "error":
			return append(t.release(""), t.ended(ev, data, false)...)
		}
		return t.hold(ev)
	}
	switch typ {
	case "response.output_item.added":
		if topView(data, "item").Get("type").String() != "reasoning" {
			t.added = append(t.added, placeOf(data))
		}
	case "response.output_item.done":
		if unphasedDone(data) {
			at := placeOf(data)
			if t.addedAfter(at) {
				if nb, ok := phasedEvent(data, phaseCommentary); ok {
					return withData(ev, nb)
				}
				return ev
			}
			t.held, t.heldAt = [][]byte{append([]byte(nil), ev...)}, at
			return nil
		}
	case "response.completed":
		return t.ended(ev, data, true)
	case "response.incomplete":
		return t.ended(ev, data, false)
	}
	return ev
}

// unphasedDone reports whether an output_item.done event's item is a
// message with no phase of its own.
func unphasedDone(data []byte) bool {
	it := topView(data, "item")
	return it.Get("type").String() == "message" && it.Get("role").String() != "user" && it.Get("phase").String() == ""
}

func (t *phaseTidy) hold(ev []byte) []byte {
	t.held = append(t.held, append([]byte(nil), ev...))
	if len(t.held) > heldMost {
		return t.release("")
	}
	return nil
}

// release is the waiting events, the message among them given phase (or
// left as it came, for "").
func (t *phaseTidy) release(phase string) []byte {
	held := t.held
	t.held = nil
	if len(held) == 0 {
		return nil
	}
	if phase != "" {
		if nb, ok := phasedEvent(eventData(held[0]), phase); ok {
			held[0] = withData(held[0], nb)
		}
	}
	return bytes.Join(held, nil)
}

// ended is the reply's last event, its output's messages given their phase
// as the stream gave them.
func (t *phaseTidy) ended(ev, data []byte, done bool) []byte {
	edited := editOutputMessages(data, topView(data, "response").Get("output"), done)
	if sameBytes(edited, data) {
		return ev
	}
	return withData(ev, edited)
}

// phasedEvent is an output_item.done event with its message given phase.
func phasedEvent(data []byte, phase string) ([]byte, bool) {
	var e map[string]any
	if decodeNumbers(data, &e) != nil {
		return nil, false
	}
	it, _ := e["item"].(map[string]any)
	if !unphased(it) {
		return nil, false
	}
	it["phase"] = phase
	nb, err := marshalPlain(e)
	return nb, err == nil
}

func (t *phaseTidy) whole(b []byte) []byte {
	if topView(b, "object").Str != "response" {
		return b
	}
	return editOutputMessages(b, topView(b, "output"), topView(b, "status").Str == "completed")
}

// Only messages can need a phase or annotations. Other items can carry
// entire images, which must stay byte-for-byte intact.
func editOutputMessages(body []byte, output gjson.Result, done bool) []byte {
	if !anyUnphased(output) && !anyBareText(output) {
		return body
	}
	var edits []rawEdit
	last := true
	for _, item := range slices.Backward(output.Array()) {
		typ := item.Get("type").Str
		if !item.IsObject() || typ == "reasoning" {
			continue
		}
		if typ == "message" {
			var msg map[string]any
			if decodeNumbers([]byte(item.Raw), &msg) != nil {
				return body
			}
			phased := givePhase(msg, last, done)
			if annotateItem(msg) || phased {
				nb, err := marshalPlain(msg)
				if err != nil {
					return body
				}
				edits = append(edits, rawEdit{item.Index, item.Index + len(item.Raw), item.Raw, bytesStr(nb)})
			}
		}
		last = false
	}
	return editedBody(body, edits)
}

func decodeNumbers(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return dec.Decode(v)
}
