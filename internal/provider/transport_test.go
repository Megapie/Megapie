package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The caller owns a refusal, including its body and Retry-After.
func TestTransportReturnsOneUnchangedRefusal(t *testing.T) {
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != `{"model":"picked"}` || r.Header.Get("Authorization") != "Bearer account-a" {
			t.Errorf("upstream received %q with %q, err %v", body, r.Header.Get("Authorization"), err)
		}
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, "busy")
	}))
	defer server.Close()
	p := Provider{ID: "chosen"}
	req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL, strings.NewReader(`{"model":"picked"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer account-a")
	res, err := p.Transport(server.Client()).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 429 || res.Header.Get("Retry-After") != "7" || string(body) != "busy" || sent.Load() != 1 {
		t.Fatalf("sent %d times, response %d %v %q, err %v", sent.Load(), res.StatusCode, res.Header, body, err)
	}
}

func TestTransportKeepsSelectedAccountAndStream(t *testing.T) {
	const event = "data: start\n\n"
	stream := strings.NewReader(event)
	reader := io.NopCloser(stream)
	reply := &http.Response{StatusCode: 200, Body: reader}
	defer reader.Close()
	p := Provider{ID: "chosen", Account: &Account{transport: func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return reply, nil
	}}}
	send := p.Transport(http.DefaultClient)
	p.Account = &Account{transport: func(*http.Request) (*http.Response, error) {
		t.Fatal("a later account replaced the selected one")
		return nil, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://chosen.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := send.Do(req)
	if err != nil || res != reply || res.Body != reader || stream.Len() != len(event) {
		t.Fatalf("stream %v, err %v", res, err)
	}
	cancel()
	if _, err := send.Do(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
}
