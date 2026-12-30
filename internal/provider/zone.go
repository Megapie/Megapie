package provider

import (
	"os"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/timezone"
)

func zoneOf(name string) (*time.Location, bool) {
	if name == "" || name == "Local" {
		return time.Local, true
	}
	return timezone.Named(name)
}

// ValidZone reports whether name is a time zone magpie can keep: an
// IANA name this magpie knows, or "" for this computer's clock.
func ValidZone(name string) bool {
	_, ok := zoneOf(name)
	return ok
}

// LocalZone is the IANA name of this computer's time zone: $TZ when it names one, else what /etc/localtime
// links to (macOS, Linux). "" when neither says (Windows, a TZ of "UTC+8"
// that names no zone).
func LocalZone() string {
	if tz, ok := os.LookupEnv("TZ"); ok {
		tz = strings.TrimPrefix(tz, ":")
		if tz != "" && tz != "Local" && ValidZone(tz) {
			return tz
		}
		return ""
	}
	if n := time.Local.String(); n != "Local" && n != "" && ValidZone(n) {
		return n
	}
	if dst, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(dst, "zoneinfo/"); ok && name != "" && ValidZone(name) {
			return name
		}
	}
	return ""
}
