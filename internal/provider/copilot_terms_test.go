package provider

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentCopilotModelTerms(t *testing.T) {
	app := copilotApp{Token: "terms-test"}
	s := copilotSession{Token: "session"}
	s.Endpoints.API = "http://127.0.0.1:1"
	copilotTermsMu.Lock()
	copilotTerms[app.Token] = map[string]bool{"new-model": true}
	copilotTermsMu.Unlock()
	defer func() {
		copilotTermsMu.Lock()
		delete(copilotTerms, app.Token)
		copilotTermsMu.Unlock()
	}()
	var requests atomic.Int32
	original := http.DefaultClient
	defer func() { http.DefaultClient = original }()
	http.DefaultClient = &http.Client{Transport: openCodeTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Path != "/models/new-model/policy" {
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
		}
		requests.Add(1)
		return &http.Response{Header: make(http.Header), StatusCode: 200, Body: http.NoBody, Request: req}, nil
	})}
	var group sync.WaitGroup
	start := make(chan struct{})
	for _, model := range []string{"ordinary", "new-model"} {
		group.Go(func() { <-start; copilotAccept(t.Context(), app, s, model) })
	}
	close(start)
	group.Wait()
	copilotAccept(t.Context(), app, s, "new-model")
	if n := requests.Load(); n != 1 {
		t.Errorf("asked to accept terms %d times, want once", n)
	}
}
