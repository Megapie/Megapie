package provider

import "net/http"

// RetryProtocol serves both model tests and live requests. The caller
// keeps its original transport, measurement and request accounting.
func (p *Provider) RetryProtocol(proto Protocol, req *http.Request, res *http.Response, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if res.StatusCode < 400 {
		return res, nil
	}
	matches := func(api Protocol, status int) bool {
		return proto == api && res.StatusCode == status && !p.PassesStatus(status)
	}
	var err error
	switch {
	case matches(Anthropic, http.StatusUnauthorized):
		res, err = retryOneAuth(*p, req, res, send)
	case matches(Gemini, http.StatusUnauthorized):
		res, err = retryGeminiBearer(*p, req, res, send)
	case matches(Chat, http.StatusTooManyRequests):
		res, err = retryZhipuCoding(*p, req, res, send)
	}
	if err != nil || res.StatusCode < 400 || !OpenCodeRequest(req) || p.PassesStatus(res.StatusCode) {
		return res, err
	}
	return p.retryOpenCode(proto, req, res, send)
}
