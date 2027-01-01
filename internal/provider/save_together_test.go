package provider

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// Two commands at once: one adds providers, the other adds its own and
// takes others out. Each says it is done, and all of it is.
func TestChangesByTwoProcessesAreAllKept(t *testing.T) {
	const n = 15
	add := func(who string) {
		t.Helper()
		for i := range n {
			id := fmt.Sprintf("%s%d", who, i)
			if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}}); err != nil {
				t.Error(err)
			}
			if who == "other" {
				if err := Delete(fmt.Sprintf("gone%d", i)); err != nil {
					t.Error(err)
				}
			}
		}
	}
	if os.Getenv("MAGPIE_TEST_OTHER_SAVES") != "" {
		add("other")
		return
	}
	ownHome(t)
	add("gone")
	other := exec.Command(os.Args[0], "-test.run=^TestChangesByTwoProcessesAreAllKept$")
	other.Env = append(os.Environ(), "MAGPIE_TEST_OTHER_SAVES=1")
	said := &strings.Builder{}
	other.Stdout, other.Stderr = said, said
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- other.Wait() }()
	var want []string
	for i := range n {
		want = append(want, fmt.Sprintf("mine%d", i), fmt.Sprintf("other%d", i))
	}
	add("mine")
	if err := <-ended; err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	ps, err := Stored()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range ps {
		got = append(got, p.ID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("after both: %v\nwant %v", got, want)
	}
}

// Two saves at once that both change one provider: it is as one of them
// has it, never put together from both, which sent a key to the address of
// another vendor's, or held one key twice and another not at all. One that
// was deleted meanwhile stays deleted.
func TestProviderSavedTwiceAtOnceIsOneOfTheTwo(t *testing.T) {
	relay := Provider{ID: "relay", Name: "Relay", Key: "K1", Keys: []KeyAccount{{Key: "K2"}}, Chat: "http://one.test/v1", Models: []string{"m"}}
	edit := func(change func(*Provider)) func() error {
		return func() error {
			p, _ := Find("relay")
			change(p)
			return Save(*p)
		}
	}
	other := func(p *Provider) { p.Chat, p.Key, p.Keys = "http://other.test/v1", "OTHER", nil }
	for _, c := range []struct {
		name         string
		base         []Provider
		theirs, ours func() error
		want         string
	}{
		{"a key put first, a key added", []Provider{relay},
			func() error { return UseKey("relay", KeyID("K2")) }, func() error { return AddKey("relay", "", "K3", "") },
			"relay http://one.test/v1 K1 K2 K3"},
		{"moved to another vendor, its key replaced", []Provider{relay},
			edit(other), func() error { _, _, err := ReplaceKey("relay", KeyID("K1"), "K9"); return err },
			"relay http://one.test/v1 K9 K2"},
		{"its key replaced, moved to another vendor", []Provider{relay},
			func() error { _, _, err := ReplaceKey("relay", KeyID("K1"), "K9"); return err }, edit(other),
			"relay http://other.test/v1 OTHER"},
		{"added by both", nil,
			func() error { return Save(relay) },
			func() error {
				return Save(Provider{ID: "relay", Name: "Mine", Key: "MINE", Chat: "http://mine.test/v1", Models: []string{"m"}})
			},
			"relay http://mine.test/v1 MINE"},
		{"deleted, a key added", []Provider{relay},
			func() error { return Delete("relay") }, func() error { return AddKey("relay", "", "K3", "") }, ""},
		{"a key added, deleted", []Provider{relay},
			func() error { return AddKey("relay", "", "K3", "") }, func() error { return Delete("relay") }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ownHome(t)
			for _, p := range append(c.base, Provider{ID: "still", Name: "Still", Key: "S", Chat: "http://still.test/v1", Models: []string{"m"}}) {
				if err := Save(p); err != nil {
					t.Fatal(err)
				}
			}
			saveBetween(t, c.theirs, c.ours)
			got := storedKeys(t)
			slices.Sort(got)
			want := []string{"still http://still.test/v1 S"}
			if c.want != "" {
				want = append([]string{c.want}, want...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("after both: %q\nwant %q", got, want)
			}
		})
	}
}

func storedKeys(t *testing.T) (out []string) {
	t.Helper()
	ps, err := Stored()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		s := p.ID + " " + p.Chat + " " + p.Key
		for _, k := range p.Keys {
			s += " " + k.Key
		}
		out = append(out, s)
	}
	return out
}

// saveBetween runs ours, with what theirs does to the file saved after ours
// has read it and before ours writes it, as another process's save is.
func saveBetween(t *testing.T, theirs, ours func() error) {
	t.Helper()
	read := func() []byte {
		b, err := os.ReadFile(Path())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	put := func(b []byte) {
		if err := writeStored(Path(), b); err != nil {
			t.Fatal(err)
		}
	}
	before := read()
	if err := theirs(); err != nil {
		t.Fatal(err)
	}
	after := read()
	put(before)
	providerWriteMu.Lock()
	n := fileReads.Load()
	done := make(chan error, 1)
	go func() { done <- ours() }()
	for fileReads.Load() == n {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // at the lock by now
	put(after)
	providerWriteMu.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
