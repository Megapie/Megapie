package timezone

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestClockOfAViewer(t *testing.T) {
	shanghai := time.FixedZone("desk", 8*60*60)
	utc := time.UTC
	for _, local := range []*time.Location{shanghai, utc, shanghai} {
		got := ForClock("Asia/Shanghai", local)
		if (got == local) != (local == shanghai) || time.Date(2026, 1, 1, 1, 0, 0, 0, utc).In(got).Hour() != 9 {
			t.Fatalf("in Shanghai with computer in %s: %v", local, got)
		}
	}
	winter := time.FixedZone("desk", -5*60*60)
	if got := ForClock("America/New_York", winter); time.Date(2026, 7, 1, 12, 0, 0, 0, utc).In(got).Hour() != 8 {
		t.Fatalf("New York summer was read in %s", got)
	}
}

func TestNamedClockDoesNotFollowTheComputer(t *testing.T) {
	for _, name := range []string{"", "Local", "Not/AZone"} {
		if got, ok := Named(name); ok || got != nil {
			t.Errorf("%q named %v", name, got)
		}
		if ForClock(name, time.UTC) != time.UTC {
			t.Errorf("%q changed the viewer's clock", name)
		}
	}
	relay := time.FixedZone("relay", 0)
	if got := ForClock("Etc/UTC", relay); got != relay {
		t.Fatalf("same clock not shared: %v", got)
	}
	got, ok := Named("Etc/UTC")
	if !ok || got.String() != "Etc/UTC" {
		t.Fatalf("relay lost its zone: %v", got)
	}
}

func TestNamedZoneSharedByConcurrentReaders(t *testing.T) {
	const n = 24
	type clocks struct{ name, viewer *time.Location }
	answers := make(chan clocks, n)
	for range n {
		go func() {
			z, _ := Named("Pacific/Auckland")
			answers <- clocks{z, ForClock("Pacific/Auckland", time.UTC)}
		}()
	}
	want, _ := Named("Pacific/Auckland")
	for range n {
		if got := <-answers; want == nil || got.name != want || got.viewer != want {
			t.Fatalf("inconsistent clocks: %p and %p, expected %p", got.name, got.viewer, want)
		}
	}
}
