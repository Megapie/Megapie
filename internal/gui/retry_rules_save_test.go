package gui

import (
	"encoding/json"

	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const legacyRouteOptions = `,"firstToken":7,"limitRestOff":true,"rateRestOff":true,"limitRestCap":90,"retryInPlaceOff":true,"retryCount":3,"retryCodes":"429","passCodes":"500-599","fallback":["b/m"],"passErrors":true`

func checkNoRouteOptions(t *testing.T, id string) {
	t.Helper()
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.FirstToken != 0 || p.LimitRestOff || p.RateRestOff || p.LimitRestCap != 0 || p.RetryInPlaceOff || p.RetryCount != nil || p.RetryCodes != "" || p.PassCodes != "" || len(p.Fallback) > 0 || p.PassErrors {
		t.Errorf("the request enabled legacy routing on %s", id)
	}
	b, err := json.Marshal(providerInfo(*p, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"firstToken", "limitRestOff", "rateRestOff", "limitRestCap", "retryInPlaceOff", "retryCount", "retryCodes", "passCodes", "fallback", "passErrors"} {
		if strings.Contains(string(b), `"`+field+`"`) {
			t.Errorf("editor still offers %s", field)
		}
	}
}

func TestProviderSaveRetryRules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	post := func(body string) int {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		return w.Code
	}
	const edit = `{"id":"agg","from":"agg","name":"Aggregator","chat":"http://127.0.0.1:8317/v1","icon":"generic","models":[],"headers":{}`

	if code := post(`{"id":"agg","name":"Aggregator","key":"sk-a","chat":"http://127.0.0.1:8317/v1","icon":"generic","new":true}`); code != 200 {
		t.Fatal(code)
	}
	if code := post(edit + legacyRouteOptions + `}`); code != 200 {
		t.Fatal(code)
	}
	checkNoRouteOptions(t, "agg")
	if code := post(edit + `}`); code != 200 {
		t.Fatal(code)
	}
	checkNoRouteOptions(t, "agg")
}
