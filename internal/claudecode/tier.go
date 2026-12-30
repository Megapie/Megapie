package claudecode

import (
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

const families = `(opus|sonnet|haiku|fable)`

var (
	fullModel  = lazyre.New(`^claude-(?:[0-9][0-9.-]*-)?` + families + `(?:[-.@:]|$)`)
	datedAlias = lazyre.New(`^` + families + `-[0-9]+(?:-[0-9]+)?-[0-9]{8}$`)
)

// ModelTier recognizes full ids such as claude-sonnet-4-6 and claude-3-5-sonnet-20241022.
func ModelTier(id string) string {
	if strings.Contains(id, "/") {
		return ""
	}
	return matchTier(fullModel, id)
}

// DatedTier recognizes the alias Claude Code 2.1.316 writes for a tier in settings.json.
func DatedTier(id string) string {
	return matchTier(datedAlias, id)
}

func matchTier(re *lazyre.RE, id string) string {
	if m := re.FindStringSubmatch(strings.ToLower(strings.TrimSuffix(id, "[1m]"))); m != nil {
		return m[1]
	}
	return ""
}

// RequestTier accepts either spelling from Claude Code. Explicit provider/model picks stay intact.
func RequestTier(id string) string {
	if tier := ModelTier(id); tier != "" {
		return tier
	}
	return DatedTier(id)
}
