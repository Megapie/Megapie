package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCodeAssistMissingModelIsReturnedWithoutSwitching(t *testing.T) {
	const notFound = `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND"}}`
	s, _ := googleGroupFor(t, []string{"u@example.com"}, "argon", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, notFound)
	})
	code, out := turnOn(t, s, claudeTurn("argon", "You are a helpful assistant."))
	if code != 404 || !strings.Contains(out, "Requested entity was not found.") {
		t.Fatalf("the turn: %d %s", code, out)
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Tries[0].Status != 404 || r.Tries[0].Rest != nil {
		t.Fatalf("the 404 try: %+v", r.Tries)
	}
	if _, ok := restOf("gemini@u@example.com"); ok {
		t.Fatalf("the account rests for a model its plan lacks: %v", rests())
	}
	if _, ok := restOf("gemini@u@example.com/argon"); ok {
		t.Fatalf("argon rests on the account: %v", rests())
	}
	assertGroupError(t, 404, notFound, false)
}
