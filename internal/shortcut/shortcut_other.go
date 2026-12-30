//go:build !windows

package shortcut

func startMenuLink() (string, error) { return "", errNoStartMenu }

func writeShortcut(string, string) (bool, error) { return false, nil }

func shortcutOpens(string, string) bool { return false }

func registerAppPath(string) {}

func registeredAppPath() bool { return false }

func unregisterAppPath(string) error { return nil }
