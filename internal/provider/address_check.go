package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// AddressCheck carries connection options only. A check must never use a
// provider's key, headers, client identity or alternate addresses.
type AddressCheck struct {
	Base, API, Proxy, ServerCA, ServerPin string
	Remote, HTTP1, InsecureTLS            bool
	Resolve                               map[string][]string
}

func (a AddressCheck) Probe(ctx context.Context) (status int, ms int64, err error) {
	base := customCut(a.API, a.Base)
	if a.Remote {
		base = magpieRoot(a.Base)
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return 0, 0, errors.New("Invalid address")
	}
	p := Provider{Chat: base, Proxy: a.Proxy, HTTP1: a.HTTP1, Resolve: a.Resolve,
		ServerCA: a.ServerCA, ServerPin: a.ServerPin, InsecureTLS: a.InsecureTLS}
	if a.Remote {
		p.Preset = RemoteMagpiePreset
		base += "/v1/models"
	}
	req, err := http.NewRequestWithContext(p.Via(ctx), http.MethodHead, base, nil)
	if err != nil {
		return 0, 0, errors.New("Invalid address")
	}
	client := &http.Client{
		Transport:     http.DefaultClient.Transport,
		Timeout:       6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, 0, errors.New("Connection timed out")
		}
		return 0, 0, errors.New("Could not connect")
	}
	resp.Body.Close()
	return resp.StatusCode, time.Since(start).Milliseconds(), nil
}
