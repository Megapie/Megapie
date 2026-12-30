package provider

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// endless backtracks without end on any id it doesn't match.
const endless = "re:(?!x)(.*)*(.*)*(.*)*!"

func forgetSlow(t *testing.T) {
	t.Helper()
	clear := func() {
		slowPatterns.Lock()
		slowPatterns.of = map[string]slowPattern{}
		slowPatterns.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

// A computer that is busy, or was asleep, makes a match look slow: a
// pattern isn't given up on for it, however often it happens.
func TestStalledMatchIsNotThePatterns(t *testing.T) {
	forgetSlow(t)
	n := 0
	b := backtracking{tail: "stalled", match: func(string) (bool, error) {
		if n++; n%2 == 1 {
			time.Sleep(20 * time.Millisecond)
			return false, errors.New("timed out")
		}
		return true, nil
	}}
	for i := range 40 {
		if !b.MatchString("a/m") {
			t.Fatalf("given up on at try %d", i)
		}
	}
}

// What a pattern took is forgotten once it wasn't slow for a while, and one
// given up on is tried again then.
func TestSlowPatternIsTriedAgain(t *testing.T) {
	forgetSlow(t)
	now := time.Now()
	patternTook("p", patternBudget+1, now)
	if !patternGivenUp("p", now) || patternGivenUp("q", now) {
		t.Fatal("not given up on")
	}
	if patternGivenUp("p", now.Add(patternAgain)) {
		t.Error("never tried again")
	}
	for i := range 20 {
		patternTook("rare", patternBudget/2, now.Add(time.Duration(i)*patternAgain))
	}
	if patternGivenUp("rare", now.Add(19*patternAgain)) {
		t.Error("slow once in a while added up")
	}
}

func serving(id string, models ...string) Provider {
	return Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Chat: "http://127.0.0.1:1/v1", Models: models}
}
