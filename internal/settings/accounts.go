package settings

import (
	"os"
	"strings"
)

// KeychainOff is whether magpie leaves the system's keychain alone for
// this process: MAGPIE_NO_KEYCHAIN set to anything but "", "0" or
// "false" (#9859, LoneFireBlossom: an instance kept apart to try Codex
// read the host's "Claude Code-credentials" item every ten minutes). No
// item is read, written or deleted: macOS' Keychain through `security`,
// Linux's Secret Service through secret-tool, Windows' Credential
// Manager. A sign-in kept in a file is still read, so Codex's auth.json
// and the Claude accounts magpie keeps in their own folders work as
// before; Claude Code's own sign-in in the Keychain reads as unknown, not
// signed out, so the account it held is neither lapsed nor saved again.
func KeychainOff() bool { return envOn("MAGPIE_NO_KEYCHAIN") }

// envOn is an on/off variable set on: anything but "", "0" or "false".
func envOn(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v != "" && v != "0" && v != "false"
}
