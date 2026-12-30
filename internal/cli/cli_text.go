package cli

import (
	"os"
	"path/filepath"
	"strings"

	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

// resolve finds what was typed among what there is: the same, then the
// same but for case, then the one whose base name or part is it.
func resolve(kind, typed string, have []string) (string, error) {
	if typed == "" {
		return "", nil
	}
	if kind == "folder" {
		if strings.HasPrefix(typed, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				typed = filepath.Join(home, typed[1:])
			}
		}
		if abs, err := filepath.Abs(typed); err == nil && (strings.ContainsRune(typed, filepath.Separator) || typed == ".") {
			typed = abs
		}
	}
	for _, h := range have {
		if h == typed {
			return h, nil
		}
	}
	for _, match := range []func(h string) bool{
		func(h string) bool { return strings.EqualFold(h, typed) },
		func(h string) bool { return strings.EqualFold(filepath.Base(h), typed) },
		func(h string) bool { return strings.Contains(strings.ToLower(h), strings.ToLower(typed)) },
	} {
		var found []string
		for _, h := range have {
			if match(h) {
				found = append(found, h)
			}
		}
		if len(found) == 1 {
			return found[0], nil
		}
		if len(found) > 1 {
			return "", fmt.Errorf("%q is more than one %s: %s", typed, kind, strings.Join(found, ", "))
		}
	}
	if len(have) == 0 {
		return "", fmt.Errorf("no %s %q: nothing here", kind, typed)
	}
	return "", fmt.Errorf("no %s %q; there are: %s", kind, typed, strings.Join(have, ", "))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
