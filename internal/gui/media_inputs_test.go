package gui

import (
	"os"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestMediaInputs(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want []string
	}{
		{nil, nil},
		{[]string{"text", "image", "pdf"}, nil},
		{[]string{"audio", "text", "video"}, []string{"video", "audio"}},
		{[]string{"Video/MP4", "audio/wav"}, []string{"video", "audio"}},
		{[]string{"image", "audio"}, []string{"audio"}},
	} {
		if got := mediaInputs(c.in); !slices.Equal(got, c.want) {
			t.Errorf("mediaInputs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestGatewayListSaysVideoAndAudio(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "p", Name: "P", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"omni", "ear", "text"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("p", "http://127.0.0.1:1/v1", []catalog.Model{
		{ID: "omni", InputModalities: []string{"text", "image", "video", "audio"}},
		{ID: "ear", InputModalities: []string{"text", "audio"}},
		{ID: "text", InputModalities: []string{"text"}},
	}); err != nil {
		t.Fatal(err)
	}
	s := providersState()
	got := map[string][]string{}
	for _, p := range s.Providers {
		if p.ID == "p" {
			for _, m := range p.Models {
				got[m.ID] = m.Inputs
			}
		}
	}
	for id, want := range map[string][]string{"omni": {"video", "audio"}, "ear": {"audio"}, "text": nil} {
		if !slices.Equal(got[id], want) {
			t.Errorf("%s says %q, want %q", id, got[id], want)
		}
	}
}
