package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

func sharingRoutes(host *http.ServeMux, w Windows) {
	routes := sync.OnceValue(func() *http.ServeMux {
		mux := http.NewServeMux()
		callerKeyRoutes(mux)
		libraryKeyRoutes(mux)
		httpsRoutes(mux, w)
		sharingSettings(mux)
		return mux
	})
	serve := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !gateway.SharingActive() {
			http.NotFound(rw, r)
			return
		}
		routes().ServeHTTP(rw, r)
	})
	for _, path := range []string{"caller-keys", "caller-keys/", "provider-keys", "account-groups", "account-groups/", "settings/gateway-key-usage", "settings/lan", "settings/tunnels", "settings/allowips", "settings/https", "settings/https/"} {
		host.Handle("/api/"+path, serve)
	}
}

func sharingSettings(mux *http.ServeMux) {
	// Sharing controls exposure; the gateway's named caller keys authenticate
	// remote clients just as they do local ones.
	mux.HandleFunc("POST /api/settings/lan", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On, NewKey bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		// the agents reaching the gateway now: one that reaches it from beyond
		// this machine is given the sharing key, which this changes
		on := agent.OnGateway()
		if err := access.ConfigureLAN(in.On, in.NewKey); err != nil {
			fail(rw, err)
			return
		}
		if gw := served.Load(); gw != nil {
			if err := gw.Relisten(); err != nil {
				fail(rw, err)
				return
			}
		}
		out := settingsState()
		if _, err := agent.Rekey(on); err != nil {
			out.Rekeyed = err.Error()
		}
		writeJSON(rw, out)
	})
	// a tunnel or proxy on this computer (cloudflared, Tailscale Funnel)
	// answered with a gateway key while sharing is off; the gateway stays
	// on loopback, so nothing listens anew
	mux.HandleFunc("POST /api/settings/tunnels", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := settings.SetTunnels(in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the allow list (lc on Discord): the addresses other computers may
	// reach magpie from, as IPs and CIDR ranges; none lets every address in.
	// One that would shut out the page saving it (magpie web, opened from
	// another computer) is refused, and so is any while MAGPIE_ALLOW_IPS
	// sets the list.
	mux.HandleFunc("POST /api/settings/allowips", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ IPs []string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if _, env := gateway.AllowIPs(); env {
			fail(rw, fmt.Errorf("%s sets the allow list; change it there", gateway.AllowIPsEnv))
			return
		}
		list, err := settings.CleanAllowIPs(in.IPs)
		if err != nil {
			fail(rw, err)
			return
		}
		if addr, out := gateway.KeepsOut(list, r); out {
			fail(rw, fmt.Errorf("that allow list would shut out %s, the address this page is open from: add it first", addr))
			return
		}
		s, err := settings.LoadChecked()
		if err != nil {
			fail(rw, err)
			return
		}
		s.AllowIPs = list
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
}
