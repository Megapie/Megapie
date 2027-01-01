package gateway

import (
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func watchers() int {
	b := make([]byte, 1<<20)
	for {
		n := runtime.Stack(b, true)
		if n < len(b) {
			b = b[:n]
			break
		}
		b = make([]byte, 2*len(b))
	}
	n := 0
	for _, g := range strings.Split(string(b), "\n\n") {
		if strings.Contains(g, "holdWriter).watch") || strings.Contains(g, "gateway.onceIn") {
			n++
		}
	}
	return n
}

func TestAQuickReplyStartsNoWatcher(t *testing.T) {
	w := watchEvery
	t.Cleanup(func() { watchEvery = w })
	held := func() *holdWriter {
		h := newHoldWriter(httptest.NewRecorder())
		h.streams, h.proto = true, provider.Responses
		return h
	}
	watchEvery = time.Hour
	was := watchers()
	h := held()
	watched := h.watch()
	if n := watchers() - was; n != 0 {
		t.Errorf("%d goroutines look at a try that has only begun", n)
	}
	if !h.heard.IsZero() {
		t.Error("silence measured before the upstream replied")
	}
	watched()

	watchEvery = time.Millisecond
	h = held()
	watched = h.watch()
	for end := time.Now().Add(10 * time.Second); watchers()-was != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines look at a try past its first look, want 1", watchers()-was)
		}
	}
	watched()
	if n := watchers() - was; n != 0 {
		t.Errorf("%d goroutines still look at a try that is over", n)
	}
}

// The end of a watch is its end: what it runs has returned, or never
// begins, however close the two come. What comes after it writes to the
// agent's reply without looking for another.
func TestNothingOfOnceInRunsPastItsEnd(t *testing.T) {
	for i := range 3000 {
		var on, begun atomic.Int32
		end := onceIn(time.Duration(i%60)*time.Microsecond, func(done <-chan struct{}) {
			begun.Add(1)
			on.Add(1)
			<-done
			runtime.Gosched()
			on.Add(-1)
		})
		for range i % 7 {
			runtime.Gosched()
		}
		end()
		if on.Load() != 0 {
			t.Fatal("still running once ended")
		}
		n := begun.Load()
		if i%100 == 0 {
			time.Sleep(200 * time.Microsecond)
		}
		if begun.Load() != n || n > 1 {
			t.Fatal("began once ended, or twice")
		}
	}
}

func TestSilenceStartsWhenStreamOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		h := newHoldWriter(rec)
		h.streams, h.proto = true, provider.Responses
		end := h.watch()
		time.Sleep(translatedQuietLongest + watchEvery)
		synctest.Wait()
		h.mu.Lock()
		premature := rec.Flushed || len(rec.Header()) != 0 || rec.Body.Len() != 0
		h.mu.Unlock()
		h.Header().Set("Content-Type", "text/event-stream")
		h.WriteHeader(200)
		time.Sleep(keepaliveEvery + watchEvery)
		synctest.Wait()
		h.mu.Lock()
		first := rec.Body.String()
		h.mu.Unlock()
		time.Sleep(translatedQuietLongest + 2*watchEvery)
		synctest.Wait()
		end()
		if premature || first != ": keepalive\n" {
			t.Fatalf("premature response %v, first heartbeat %q", premature, first)
		}
		if got := rec.Body.String(); strings.Count(got, "event: response.failed") != 1 || !strings.Contains(got, "sent nothing") {
			t.Fatalf("expected a single timeout after the open stream went quiet: %q", got)
		}
	})
}

// A stream's first look comes watchEvery after it began, not one later.
func TestTheFirstLookIsOnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		h := newHoldWriter(rec)
		h.streams, h.proto = true, provider.Responses
		h.Header().Set("Content-Type", "text/event-stream")
		h.WriteHeader(200)
		h.wrote = time.Now().Add(-keepaliveEvery)
		end := h.watch()
		time.Sleep(watchEvery - time.Nanosecond)
		synctest.Wait()
		h.mu.Lock()
		early := rec.Flushed || rec.Body.Len() != 0
		h.mu.Unlock()
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		end()
		if early {
			t.Error("heartbeat before first tick")
		}
		if !rec.Flushed || rec.Body.String() != ": keepalive\n" {
			t.Fatalf("first tick %q", rec.Body)
		}
	})
}
