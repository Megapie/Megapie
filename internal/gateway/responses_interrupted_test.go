package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesFunctionAtInterruptedEnd(t *testing.T) {
	for _, stop := range []string{"length", "filter", "error"} {
		t.Run(stop, func(t *testing.T) {
			w := httptest.NewRecorder()
			enc := responsesEncoder{w: newSSEWriter(w), model: "m"}
			enc.event(Event{Kind: KToolStart, ID: "ok", Name: "forecast"})
			enc.event(Event{Kind: KToolArgs, Text: `{"city":"Paris"}`})
			enc.event(Event{Kind: KToolStart, ID: "cut", Name: "forecast"})
			enc.event(Event{Kind: KToolArgs, Text: `{"city":`})
			terminal := "response.incomplete"
			if stop == "error" {
				enc.event(Event{Kind: KError, Text: "stream lost", Status: 502})
				terminal = "response.failed"
			} else {
				enc.event(Event{Kind: KStop, Stop: stop})
				enc.finish()
			}
			out := w.Body.String()
			_, last, found := strings.Cut(out, "event: "+terminal)
			if !found || !strings.Contains(last, `"ok"`) || strings.Contains(last, `"cut"`) || strings.Count(out, "event: response.output_item.done") != 1 || strings.Count(out, "event: response.function_call_arguments.done") != 1 {
				t.Errorf("want only the complete call in %s and done events, got %s", terminal, out)
			}
		})
	}
}
