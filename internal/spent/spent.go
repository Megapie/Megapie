// Package spent keeps what a vendor gave for a refresh token it takes once.
// The new tokens not saved (a full disk, a file another program holds open
// on Windows), the next renewal has only the old one to send. The vendor
// refuses it as spent, and the account is signed out for good. host.js keeps
// a plugin's so too (unsaved).
package spent

import (
	"maps"
	"sync"
)

// Tokens is what was given, as T, for each refresh token sent, kept until
// the refresh token given with it is sent in turn.
type Tokens[T any] struct {
	mu sync.Mutex
	m  map[sent]given[T]
}

// sent is a refresh token and the endpoint it was sent to.
type sent struct{ to, refresh string }

type given[T any] struct {
	all     T
	refresh string
}

// Renew is what the endpoint to gave for refresh before, or what ask, which
// sends it, gets: all of it, and the refresh token to send next.
func (t *Tokens[T]) Renew(to, refresh string, ask func() (all T, next string, err error)) (T, error) {
	t.mu.Lock()
	maps.DeleteFunc(t.m, func(s sent, g given[T]) bool { return s.to == to && g.refresh == refresh })
	g, ok := t.m[sent{to, refresh}]
	t.mu.Unlock()
	if ok {
		return g.all, nil
	}
	all, next, err := ask()
	if err != nil || next == "" || next == refresh {
		return all, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[sent]given[T]{}
	}
	t.m[sent{to, refresh}] = given[T]{all, next}
	return all, nil
}
