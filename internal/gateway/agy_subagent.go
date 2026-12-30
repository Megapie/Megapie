package gateway

import (
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

func agySubagent(proto provider.Protocol, named string) string {
	if proto != provider.Gemini || !agyOwnModel(named) {
		return ""
	}
	return provider.AgySubagentModel()
}

// agyOwnModel says name is one of agy's own models as its requests name
// them: a bare Gemini name, never a custom model of magpie's, whose name
// is provider/model.
func agyOwnModel(name string) bool {
	name = strings.TrimPrefix(name, "models/")
	return strings.HasPrefix(strings.ToLower(name), "gemini-") && !strings.Contains(name, "/")
}
