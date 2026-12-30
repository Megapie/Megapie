package gui

import (
	"strings"
	"testing"
)

func allPageClients(t *testing.T) {
	old := pageShown
	t.Cleanup(func() { pageShown = old })
	pageShown = func(string) bool { return true }
}

func TestActiveClients(t *testing.T) {
	old := pageShown
	defer func() { pageShown = old }()
	pageShown = func(id string) bool { return id == "usage" }
	page := new(clientPage).activeClients([]byte(`<link rel="stylesheet" href="plugins/library/always.css?v=1"><link rel="stylesheet" data-href="plugins/library/library.css?v=1"><script data-src="plugins/library/client.js?v=2"></script><script src="plugins/usage/page.js?v=3"></script><script src="app.js"></script>`))
	if strings.Contains(string(page), "library") || !strings.Contains(string(page), "usage/page.js") || !strings.Contains(string(page), "app.js") {
		t.Fatalf("wrong assets: %s", page)
	}
}
