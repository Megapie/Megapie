package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPluginPageAssetPolicy(t *testing.T) {
	pagePlugins(t)
	page := pluginPages()[0]
	for _, host := range []string{"127.0.0.1:3437", "localhost"} {
		t.Run(host, func(t *testing.T) {
			handler := pageMux()
			for _, file := range []string{"index.html", pluginBridgePath, "app.js", "style.css", "icon.svg"} {
				url := PluginPagePrefix + page.token + "/" + file
				r := httptest.NewRequest("GET", url, nil)
				r.Host = host
				w := do(handler, r)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: HTTP %d", file, w.Code)
				}
				policy := w.Header().Get("Content-Security-Policy")
				folder := host + PluginPagePrefix + page.token + "/"
				source := "https://" + folder + " http://" + folder
				for _, directive := range []string{"script-src", "style-src", "img-src", "font-src", "media-src"} {
					if !strings.Contains(policy, directive+" "+source) {
						t.Errorf("%s: %s cannot load the page's own files: %s", file, directive, policy)
					}
				}
				for _, directive := range []string{"sandbox allow-scripts", "connect-src 'none'", "frame-src 'none'", "form-action 'none'"} {
					if !strings.Contains(policy, directive) {
						t.Errorf("%s: missing %s", file, directive)
					}
				}
			}
		})
	}
}

// A browser's page (magpie web) names its folder with a scheme: WebKit
// takes a scheme-less source's scheme from the sandboxed frame's opaque
// origin and matched nothing, so iOS Safari loaded no script (#4198).
// Served over http, or https with TLS ended by a proxy in front, both
// schemes are named, on the Host the browser asked for; what the proxy
// says in its forwarding headers changes nothing.
func TestPluginPageWebPolicyNamesItsScheme(t *testing.T) {
	pagePlugins(t)
	page := pluginPages()[0]
	for _, c := range []struct {
		name, host string
		hdr        map[string]string
	}{
		{"http", "192.168.1.5:3430", nil},
		{"https behind nginx", "magpie.test.xyz", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "1.2.3.4"}},
		{"https behind Cloudflare", "magpie.test.xyz", map[string]string{"X-Forwarded-Proto": "https", "Cf-Visitor": `{"scheme":"https"}`, "X-Forwarded-Host": "evil.example"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", PluginPagePrefix+page.token+"/index.html", nil)
			r.Host = c.host
			for k, v := range c.hdr {
				r.Header.Set(k, v)
			}
			w := do(pageMux(), r)
			if w.Code != http.StatusOK {
				t.Fatalf("HTTP %d", w.Code)
			}
			policy := w.Header().Get("Content-Security-Policy")
			folder := c.host + PluginPagePrefix + page.token + "/"
			want := "https://" + folder + " http://" + folder
			for _, d := range []string{"script-src " + want + ";", "style-src " + want + " 'unsafe-inline';", "img-src " + want + " data:;", "font-src " + want + ";", "media-src " + want + ";"} {
				if !strings.Contains(policy, d) {
					t.Errorf("policy has no %q: %s", d, policy)
				}
			}
			// no source without its scheme is left
			for _, d := range strings.Split(policy, ";") {
				for _, src := range strings.Fields(d)[1:] {
					if strings.Contains(src, "/_magpie/") && !strings.HasPrefix(src, "https://") && !strings.HasPrefix(src, "http://") {
						t.Errorf("scheme-less source %q in %s", src, policy)
					}
				}
			}
			if strings.Contains(policy, "evil.example") {
				t.Errorf("a forwarding header named a host: %s", policy)
			}
		})
	}
}
