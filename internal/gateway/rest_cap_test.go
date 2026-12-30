package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A restricted OpenAI key lacks some endpoints' scopes and answers those
// 401 "Missing scopes": the key serves every other request, so it isn't
// set aside, however often a gateway key holder asks the endpoint it
// lacks. A 401 that says the key is bad still rests it.
func TestMissingScopeRestsNoKey(t *testing.T) {
	forgetRouting()
	s := &Server{}
	c := candidate{p: provider.Provider{ID: "scoped", Key: "sk-restricted"}, model: "gpt-image-1", rest: "scoped#k"}
	for _, x := range []struct {
		status int
		body   string
	}{
		{401, `{"error":{"message":"You have insufficient permissions for this operation. Missing scopes: api.model.images.request. Check that you have the correct role in your organization or project, and if you're using a restricted API key, that it has the necessary scopes.","type":"invalid_request_error"}}`},
		{403, `{"error":{"message":"Missing scopes: api.responses.write"}}`},
	} {
		for i := 0; i < 8; i++ {
			if r := s.restAfter(&c, x.status, http.Header{}, []byte(x.body)); r.By != "off" || time.Until(r.Until) > 0 {
				t.Fatalf("%d missing scope #%d rests the key %v by %s (%s)", x.status, i+1, time.Until(r.Until).Round(time.Second), r.By, r.Why)
			}
		}
	}
	if r := s.restAfter(&c, 401, http.Header{}, []byte(`{"error":{"message":"Incorrect API key provided"}}`)); r.By != "backoff" || time.Until(r.Until) < 30*time.Second {
		t.Fatalf("a bad key's 401 rests %v by %s", time.Until(r.Until).Round(time.Second), r.By)
	}
}
