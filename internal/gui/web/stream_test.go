package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/testenv"
)

func TestToGatewayStreamOutlivesTheRequestsLastRead(t *testing.T) {
	l := testenv.NewLateEnd(t)
	gw := httptest.NewServer(l.Service())
	t.Cleanup(gw.Close)
	t.Setenv("MAGPIE_ADDR", gw.Listener.Addr().String())
	srv := httptest.NewServer(l.Front(onePort(func() *gateway.Server { return nil }, http.NotFoundHandler())))
	t.Cleanup(srv.Close)
	l.Check(srv.URL + "/v1/messages")
}
