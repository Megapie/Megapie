package cli

import (
	"strings"
	"testing"
)

// Only a magpie that serves pages runs plugins' page services; a command
// that does its work and ends leaves them to the app (#5187).
func TestServesPages(t *testing.T) {
	for _, args := range [][]string{{"web"}, {"serve"}, {"tray"}, {"app"}, {"gui", "settings"}, {"panel"}, {"-Embedding"}} {
		if !servesPages(args) {
			t.Errorf("%q serves no pages, want it to", args)
		}
	}
	for _, args := range [][]string{{"tui"}, {"plugin", "update"}, {"plugin", "list"}, {"plugin", "add", "x"}, {"claude"}, {"daemon", "install"}, {"autostart"}, {"providers"}} {
		if servesPages(args) {
			t.Errorf("%q serves pages, want it not to", args)
		}
	}
	if servesPages(nil) != hasGUI {
		t.Errorf("bare invocation serves pages = %v, want %v", servesPages(nil), hasGUI)
	}
	if servesPages([]string{"magpie://import?x"}) != hasGUI {
		t.Errorf("a MegaPie: link serves pages %v, want it to as the app opens it (%v)", !hasGUI, hasGUI)
	}
}

func TestHelpListsAvailableInterfaces(t *testing.T) {
	help := mainUsage()
	if strings.Contains(help, "megapie tui") || !strings.Contains(help, "megapie web") || !strings.Contains(help, "megapie serve") {
		t.Error("help must list web and serve without offering a terminal UI")
	}
}

func TestHeadlessWithoutArgumentsShowsHelp(t *testing.T) {
	if hasGUI {
		t.Skip("requires a nogui build")
	}
	helpHome(t)
	got, err := runOut(t)
	if err != nil || got != mainUsage() {
		t.Fatalf("bare headless invocation: %v, output %q", err, got)
	}
}
