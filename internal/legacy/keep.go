package legacy

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
)

// Keep is now, what MegaPie is about to write over was in a folder that is
// still magpie's, with only what MegaPie changed changed: as is was read and
// written by MegaPie with nothing changed, so what as lacks of was, or has
// otherwise, is magpie's and stays as it was.
func Keep(was, as, now []byte) ([]byte, error) {
	var v [3]any
	for i, b := range [][]byte{was, as, now} {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if err := d.Decode(&v[i]); err != nil {
			return nil, err
		}
	}
	if reflect.DeepEqual(v[1], v[2]) {
		return was, nil
	}
	b, err := json.MarshalIndent(keep(v[0], v[1], v[2]), "", "  ")
	return append(b, '\n'), err
}

func keep(was, as, now any) any {
	if reflect.DeepEqual(as, now) {
		return was
	}
	switch now := now.(type) {
	case map[string]any:
		if was, ok := was.(map[string]any); ok {
			as, _ := as.(map[string]any)
			return keepFields(was, as, now)
		}
	case []any:
		was, _ := was.([]any)
		as, _ := as.([]any)
		for _, key := range []string{"id", "name", "dir"} {
			w, ok := rowsBy(key, was)
			a, ok2 := rowsBy(key, as)
			n, ok3 := rowsBy(key, now)
			if ok && ok2 && ok3 {
				return keepRows(key, was, w, a, n, now)
			}
		}
	}
	return now
}

func keepFields(was, as, now map[string]any) map[string]any {
	out := maps.Clone(now)
	for k, v := range now {
		if w, had := was[k]; had {
			out[k] = keep(w, as[k], v)
		} else if reflect.DeepEqual(as[k], v) {
			delete(out, k)
		}
	}
	for k, w := range was {
		_, mine := as[k]
		if _, ok := now[k]; !ok && !mine {
			out[k] = w
		}
	}
	return out
}

// keepRows are now's rows, then those of was that MegaPie doesn't read.
func keepRows(key string, rows []any, was, as, now map[string]any, order []any) []any {
	out := make([]any, 0, len(order))
	for _, row := range order {
		id := row.(map[string]any)[key].(string)
		if w, had := was[id]; had {
			row = keep(w, as[id], row)
		}
		out = append(out, row)
	}
	for _, row := range rows {
		id := row.(map[string]any)[key].(string)
		_, mine := as[id]
		if _, ok := now[id]; !ok && !mine {
			out = append(out, row)
		}
	}
	return out
}

// rowsBy are rows by what each has at key; not ok when one has nothing
// there, or two have the same.
func rowsBy(key string, rows []any) (by map[string]any, ok bool) {
	by = make(map[string]any, len(rows))
	for _, row := range rows {
		m, _ := row.(map[string]any)
		id, _ := m[key].(string)
		if _, twice := by[id]; id == "" || twice {
			return nil, false
		}
		by[id] = row
	}
	return by, true
}
