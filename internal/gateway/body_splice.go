package gateway

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/tidwall/gjson"
)

func isSystemRole(m gjson.Result) bool { return systemRole(m.Get("role").String()) }

func systemRole(role string) bool { return role == "system" || role == "developer" }

// at says whether r's raw text is where its Index says in body: gjson
// sets no Index for a value it can't place.
func at(body []byte, r gjson.Result) bool {
	return r.Index > 0 && r.Index+len(r.Raw) <= len(body) && string(body[r.Index:r.Index+len(r.Raw)]) == r.Raw
}

// spliced is body with r's value replaced by v.
func spliced(body []byte, r gjson.Result, v []byte) []byte {
	return splice(body, r, v).in(body)
}

func splice(body []byte, r gjson.Result, v []byte) bodySplice {
	if !at(body, r) {
		return bodySplice{}
	}
	return bodySplice{at: r.Index, old: len(r.Raw), now: bytesStr(v)}
}

// appending adds item at the end of body's array r.
func appending(body []byte, r gjson.Result, item []byte) bodySplice {
	if !at(body, r) {
		return bodySplice{}
	}
	end := r.Index + len(r.Raw) - 1 // its ]
	sep := ","
	if firstByte(body[r.Index+1:]) == ']' {
		sep = ""
	}
	return bodySplice{at: end, now: sep + string(item)}
}

// prepending puts item first in body's array r.
func prepending(body []byte, r gjson.Result, item []byte) bodySplice {
	if !at(body, r) {
		return bodySplice{}
	}
	sep := ","
	if firstByte(body[r.Index+1:]) == ']' {
		sep = ""
	}
	return bodySplice{at: r.Index + 1, now: string(item) + sep}
}

// withTopField is the object body with a field it doesn't have added
// first.
func withTopField(body []byte, key string, v []byte) []byte {
	return topField(body, key, v).in(body)
}

func topField(body []byte, key string, v []byte) bodySplice {
	i := bytes.IndexByte(body, '{')
	if i < 0 {
		return bodySplice{}
	}
	sep := ","
	if firstByte(body[i+1:]) == '}' {
		sep = ""
	}
	return bodySplice{at: i + 1, now: string(rawJSON(key)) + ":" + string(v) + sep}
}

// firstByte is b's first byte that isn't JSON's white space, 0 for none.
func firstByte(b []byte) byte {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\n', '\r':
		default:
			return c
		}
	}
	return 0
}

func insertAt(body []byte, i int, s string) []byte {
	return bodySplice{at: i, now: s}.in(body)
}

// bodySplice is one change to a body: its old bytes at at become now. One
// with no now changes nothing.
type bodySplice struct {
	at, old int
	now     string
}

// in is body with the change made, in bytes of its own, or body itself.
func (s bodySplice) in(body []byte) []byte {
	if s.now == "" {
		return body
	}
	out := make([]byte, 0, len(body)-s.old+len(s.now))
	out = append(out, body[:s.at]...)
	out = append(out, s.now...)
	return append(out, body[s.at+s.old:]...)
}

// known is what is known of out, body with the change made to it, of what is
// known of body when that is held; nil when the change isn't inside one
// field of body, and out is to be read for itself.
func (s bodySplice) known(body, out []byte) *heldLong {
	was, held := heldLongOf(body)
	if !held || !was.valid || len(out) < validMemoMin {
		return nil
	}
	at, end := s.at-skipJSONSpace(body, 0), len(s.now)-s.old
	i := slices.IndexFunc(was.members, func(m memberSpan) bool {
		// all of the value, or a part of it that leaves its first and last
		// byte: the field ends where it did
		return m.v0 == at && m.v1 == at+s.old || m.v0 < at && at+s.old < m.v1
	})
	if i < 0 {
		return nil
	}
	m := was.members[i]
	e := longAfter(body, out, shiftMembers(was.members, m.v0, m.v1-m.v0, m.v1-m.v0+end),
		bodyEdit{at: s.at, old: s.old, now: len(s.now)})
	if was.indexed && !e.indexed && out[was.list] == '[' {
		// changed in the conversation: that is read for itself, but for the
		// first part of it, known since the request before
		if _, talk, ok := checkTalk(out, was.list); ok {
			e.talkRead = talk
			if e.seen != nil {
				e.seen.past, e.seen.list = talk.past, talk.list
			}
		}
	}
	return e
}

// rawEdit is a value of a body, raw from at to end, and what is written in
// its place.
type rawEdit struct {
	at, end   int
	raw, with string
}

func replaceValue(edits []rawEdit, body, old []byte, value string) []rawEdit {
	if string(old) == value {
		return edits
	}
	if at, ok := offsetIn(body, old); ok {
		return append(edits, rawEdit{at, at + len(old), bytesStr(old), value})
	}
	return edits
}

// editedBody is body with the edits written in it, the rest of it byte for
// byte as it was; body itself when there is none, or they don't fit it.
func editedBody(body []byte, edits []rawEdit) []byte {
	out := spliceValues(body, edits)
	if !sameSlice(body, out) && !jsonCheck(out) {
		return body
	}
	return out
}

// spliceValues joins edits at known JSON boundaries. For offsets supplied
// by gjson, editedBody checks the resulting document as well.
func spliceValues(body []byte, edits []rawEdit) []byte {
	if len(edits) == 0 {
		return body
	}
	slices.SortFunc(edits, func(a, b rawEdit) int { return cmp.Compare(a.at, b.at) })
	n := len(body)
	last := 0
	for _, e := range edits {
		if e.at < last || e.end < e.at || e.end > len(body) || string(body[e.at:e.end]) != e.raw {
			return body // overlapping, as a key spelled twice: as it came
		}
		n += len(e.with) - len(e.raw)
		last = e.end
	}
	out := make([]byte, 0, n)
	last = 0
	for _, e := range edits {
		out = append(out, body[last:e.at]...)
		out = append(out, e.with...)
		last = e.end
	}
	out = append(out, body[last:]...)
	return out
}

// Chat-only vendors can reject the developer role (#2955). Preserve
// the position of the message in the cached prefix (#502).
func developerAsSystem(body []byte, field string) []byte {
	return spliceValues(body, developerRoles(body, field))
}

func developerRoles(body []byte, field string) []rawEdit {
	if !bodyHas(body, `"developer"`) && !mayEscapeASCII(body) {
		return nil
	}
	list, found, _ := topMember(body, field)
	if !found {
		return nil
	}
	var edits []rawEdit
	eachElement(list, func(item []byte) bool {
		role := memberOrNil(item, "role")
		if !jsonStringIs(role, "developer") {
			return true
		}
		if field == "input" {
			typ := memberOrNil(item, "type")
			if typ != nil && string(typ) != "null" && !jsonStringIs(typ, "message") {
				return true
			}
		}
		edits = replaceValue(edits, body, role, `"system"`)
		return true
	})
	return edits
}

// withMembers replaces existing members, including every spelling of
// a repeated key. withTopMembers also inserts the fields not present.
func withMembers(body []byte, set map[string][]byte) []byte {
	fields := make([]encodedField, 0, len(set))
	for k, v := range set {
		fields = append(fields, encodedField{name: k, val: v})
	}
	return spliceValues(body, memberEdits(body, fields, false))
}

func withTopMembers(body []byte, fields map[string]any) []byte {
	return spliceValues(body, topEdits(body, fields))
}

func topEdits(body []byte, fields map[string]any) []rawEdit {
	top, ok := fieldsSet(fields)
	if !ok {
		return nil
	}
	return memberEdits(body, top.set, true)
}

func nestedEdits(body, object []byte, fields map[string]any) []rawEdit {
	at, ok := offsetIn(body, object)
	if !ok {
		return nil
	}
	edits := topEdits(object, fields)
	for i := range edits {
		edits[i].at += at
		edits[i].end += at
	}
	return edits
}

func memberEdits(body []byte, fields []encodedField, add bool) []rawEdit {
	raw, members, ok := topMembers(body)
	if !ok {
		return nil
	}
	lead := skipJSONSpace(body, 0)
	var edits []rawEdit
	var missing []encodedField
	for _, f := range fields {
		if !jsonCheckAt(f.val, 1) {
			return nil
		}
		found := false
		for _, m := range members {
			if !keyIs(raw[m.k0:m.k1], f.name) {
				continue
			}
			found = true
			old := raw[m.v0:m.v1]
			if !bytes.Equal(old, f.val) {
				edits = append(edits, rawEdit{lead + m.v0, lead + m.v1, bytesStr(old), bytesStr(f.val)})
			}
		}
		if !found && add {
			missing = append(missing, f)
		}
	}
	if len(missing) != 0 {
		slices.SortFunc(missing, func(a, b encodedField) int { return cmp.Compare(a.name, b.name) })
		var prefix []byte
		for i, f := range missing {
			if i > 0 {
				prefix = append(prefix, ',')
			}
			prefix = append(append(append(prefix, f.key...), ':'), f.val...)
		}
		if len(members) > 0 {
			prefix = append(prefix, ',')
		}
		edits = append(edits, rawEdit{at: lead + 1, end: lead + 1, with: bytesStr(prefix)})
	}
	return edits
}
