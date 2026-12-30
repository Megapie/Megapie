package agent

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// With an older omp keeping max or native compaction off magpie's models,
// omp's row and magpie doctor name that omp and what is off, though the
// row's version is the newer one's (TomXPRIME on #11351 and #11363); with
// nothing kept off, neither says a word.
func TestOmpOldSaid(t *testing.T) {
	home, mine := ompHome(t, "16.3.5")
	tern := ternOmpAt(t, home, "19.8.14")
	was, resync := loginPath, ompResync
	t.Cleanup(func() { loginPath, ompResync = was, resync })
	ompResync = func() {}
	emptyRegistry(t)
	astra := func(native bool, efforts ...string) {
		t.Helper()
		p := provider.Provider{ID: "a", Name: "A", Key: "k", Responses: "http://127.0.0.1:1/v1", Models: []string{"astra"}, NativeCompaction: native}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := provider.SetModelEfforts("a/astra", efforts); err != nil {
			t.Fatal(err)
		}
	}
	astra(true, "high", "max")
	said := func(name string, want OmpOld) {
		t.Helper()
		c, ok := omp(home).CLI()
		if !ok {
			t.Fatalf("%s: no CLI", name)
		}
		why := ""
		for _, f := range Doctor() {
			if f.About == "omp" {
				why = f.Why
				if f.State != gateway.DoctorOK {
					t.Errorf("%s: doctor's state %q", name, f.State)
				}
			}
		}
		if want == (OmpOld{}) {
			if c.OmpOld != nil || strings.Contains(why, "models.yml, so") {
				t.Errorf("%s: the row says %+v, doctor %q, want neither", name, c.OmpOld, why)
			}
			return
		}
		if c.OmpOld == nil || *c.OmpOld != want {
			t.Errorf("%s: the row says %+v, want %+v", name, c.OmpOld, want)
		}
		at := "~" + strings.TrimPrefix(want.Path, home)
		first, what := "omp "+want.Version+" at "+at+" is too old for ", "the level max;"
		if want.Version == "" {
			first = "the version of the omp at " + at + " can't be read, and an old one doesn't take "
		}
		switch {
		case want.Max && want.Compaction:
			what = "the level max and native compaction;"
		case want.Compaction:
			what = "native compaction;"
		}
		if !strings.HasPrefix(why, first+what) || strings.Contains(why, home) {
			t.Errorf("%s: doctor says %q, want %q first and no home folder", name, why, first+what)
		}
	}
	older := func() []string { return []string{filepath.Dir(mine), filepath.Dir(tern)} }
	loginPath = older
	said("omp not on MegaPie", OmpOld{})
	if err := omp(home).Apply("model", "megapie/a/astra"); err != nil {
		t.Fatal(err)
	}
	// 16.3.5 takes native compaction, not max
	said("the older a terminal's", OmpOld{Path: mine, Version: "16.3.5", Max: true})
	astra(true, "high")
	said("no model has max", OmpOld{})
	astra(true, "high", "max")
	loginPath = func() []string { return []string{filepath.Dir(tern), filepath.Dir(mine)} }
	said("Tern's a terminal's", OmpOld{})

	// one that says no version, first on a terminal's PATH
	mute := filepath.Join(home, "mute", "omp")
	if runtime.GOOS == "windows" {
		mute += ".exe"
	}
	writeAll(t, map[string]string{mute: "#!/bin/sh\nexit 3\n"})
	loginPath = func() []string { return []string{filepath.Dir(mute), filepath.Dir(tern)} }
	said("a terminal's says no version", OmpOld{Path: mute, Max: true, Compaction: true})

	// 16.2.12 takes neither
	mine = ompOwnAt(t, home, "16.2.12")
	loginPath = older
	said("neither taken", OmpOld{Path: mine, Version: "16.2.12", Max: true, Compaction: true})
	astra(true, "high")
	said("native compaction alone", OmpOld{Path: mine, Version: "16.2.12", Compaction: true})
	// on Chat no omp is asked to compact natively
	if err := omp(home).Field("protocol").Set("openai-completions"); err != nil {
		t.Fatal(err)
	}
	said("on Chat", OmpOld{})
	if err := omp(home).Field("protocol").Set(""); err != nil {
		t.Fatal(err)
	}
	astra(false, "high")
	said("the switch off", OmpOld{})
	astra(false, "high", "max")
	said("the switch off, max", OmpOld{Path: mine, Version: "16.2.12", Max: true})
}

// emptyRegistry is an npm registry with no package in it, asked in place of
// npm's own: a row asks for omp's newest version too.
func emptyRegistry(t *testing.T) {
	t.Helper()
	reg := httptest.NewServer(http.NotFoundHandler())
	useRegistry(t, reg.URL)
	versions, latests = memo{}, memo{}
	t.Cleanup(func() { reg.Close(); versions, latests = memo{}, memo{} })
}

// Another omp than the last time the Agents page asked has the agents'
// lists written again, once: Max is back when the older is gone, and out
// before one installed reads the file (#11351).
func TestOmpSeenWritesAgain(t *testing.T) {
	resync := ompResync
	n := 0
	ompResync = func() { n++ }
	ompLast.told, ompLast.version = false, ""
	t.Cleanup(func() { ompResync, ompLast.told, ompLast.version = resync, false, "" })
	var got []int
	for _, v := range []string{"16.3.5", "16.3.5", "19.8.14", "19.8.14", "", "19.8.14"} {
		ompSeen(v)
		got = append(got, n)
	}
	if want := []int{0, 0, 1, 1, 2, 3}; !slices.Equal(got, want) {
		t.Errorf("written again %v, want %v", got, want)
	}
}
