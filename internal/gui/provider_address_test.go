package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProviderCheckAddress(t *testing.T) {
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
	}))
	defer other.Close()
	var hits atomic.Int32
	chosen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "HEAD" || r.ContentLength != 0 || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Cookie") != "" {
			t.Error("address check sent more than an anonymous HEAD")
		}
		switch r.URL.Path {
		case "/here/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
		case "/backup/v1":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/unavailable":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected probe path %s", r.URL.Path)
		}
	}))
	defer chosen.Close()
	check := func(base string, remote bool, status int) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"base": base, "remote": remote, "api": "chat", "proxy": "direct",
			"key": "must-not-leave", "headers": map[string]string{"X-API-Key": "secret"},
			"addresses": []string{other.URL}, "chat": other.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/provider/check-address", bytes.NewReader(body)))
		if status == 0 {
			if rec.Code != 400 || strings.Contains(rec.Body.String(), "secret") {
				t.Fatalf("expected a safe rejection, got HTTP %d: %.120s", rec.Code, rec.Body.String())
			}
			return
		}
		var result struct {
			Status int
			MS     *int64
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Status != status || result.MS == nil || *result.MS < 0 {
			t.Fatalf("want status %d and time, got HTTP %d: %.120s", status, rec.Code, rec.Body.String())
		}
	}
	check(strings.TrimPrefix(chosen.URL, "http://")+"/here/v1", true, 401)
	check(chosen.URL+"/backup/v1/chat/completions", false, 302)
	check(chosen.URL+"/unavailable", false, 503)
	check("http://user:secret@"+strings.TrimPrefix(chosen.URL, "http://"), true, 0)
	check(chosen.URL+"/?key=secret", false, 0)
	check("file:///secret", false, 0)
	check("", true, 0)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	check(closed.URL, true, 0)
	if hits.Load() != 3 || otherHits.Load() != 0 {
		t.Fatalf("hits on selected address %d, other addresses %d", hits.Load(), otherHits.Load())
	}
}
