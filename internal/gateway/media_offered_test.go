package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestBareMediaUsesOfferedProvider(t *testing.T) {
	for _, m := range mediaKindModels {
		for _, choice := range []string{"unlisted", "unticked", "off for agents", "selected group"} {
			t.Run(m+"/"+choice, func(t *testing.T) {
				s, asked := mediaVendors(t, false)
				switch choice {
				case "selected group":
					orderedTestGroup(t, m, "y/"+m)
				case "off for agents":
					if err := provider.SetAgentsOff([]string{"x/" + m}, true); err != nil {
						t.Fatal(err)
					}
				default:
					p, err := provider.Find("x")
					if err != nil {
						t.Fatal(err)
					}
					if choice == "unlisted" {
						p.Unlisted = true
					} else {
						p.HiddenDrawers = []string{"gpt-image-1"}
						p.HiddenVideomakers = []string{"vid-1"}
						p.HiddenAPIModels = []string{"embed-1", "rerank-1", "tts-1", "whisper-1"}
					}
					if err := provider.Save(*p); err != nil {
						t.Fatal(err)
					}
				}
				askMedia(t, s, m, m)
				if got := asked(); got != "y" {
					t.Errorf("bare %s went to %q, want y", m, got)
				}
				askMedia(t, s, m, "x/"+m)
				if got := asked(); got != "x" {
					t.Errorf("explicit x/%s went to %q", m, got)
				}
			})
		}
	}
}

func TestBareMediaUsesGroupRotation(t *testing.T) {
	for _, m := range mediaKindModels {
		t.Run(m, func(t *testing.T) {
			s, asked := mediaVendors(t, false)
			rotate, on := provider.Rotate, true
			if err := provider.ConfigureGroup(provider.AutoGroupID(m), []string{"y/" + m, "x/" + m}, &rotate, &on); err != nil {
				t.Fatal(err)
			}
			for range 4 {
				askMedia(t, s, m, m)
			}
			if got := asked(); got != "yxyx" {
				t.Errorf("%s went to %q, want yxyx", m, got)
			}
		})
	}
}
