package compat

import (
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

// zcodeEndedWords and zcodeSpentWords are the ZCode plugin's own answers
// for a Start Plan trial entry (<model>-Trial) it can't serve, given before
// anything is sent: a 400 "ZCode has no active limited quota for
// GLM-5.3-Trial" when no live plan holds the model any more (the trial
// ended), and a 429
// "ZCode's limited quota for glm-5.3 is exhausted or temporarily
// unavailable" when its bucket is spent. The plugin's words, after any
// "<provider>: " put in front of them.
var (
	zcodeEndedWords = lazyre.New(`(?:^|: )ZCode has no active limited quota for (\S+)$`)
	zcodeSpentWords = lazyre.New(`(?:^|: )ZCode's limited quota for (\S+) is exhausted or temporarily unavailable$`)
)

func Trial(id, model string) bool {
	return id == "zcode" && strings.HasSuffix(strings.ToLower(model), "-trial")
}

// The plugin names the bucket without -Trial when spent, and the
// whole entry when its plan ended (#3661).
func TrialSpent(model string, status int, message string) bool {
	said := strings.TrimSpace(message)
	switch status {
	case http.StatusBadRequest:
		m := zcodeEndedWords.FindStringSubmatch(said)
		return m != nil && strings.EqualFold(m[1], model)
	case http.StatusTooManyRequests:
		// the plugin names the bucket's own model, the entry less -Trial
		m := zcodeSpentWords.FindStringSubmatch(said)
		return m != nil && strings.EqualFold(m[1]+"-Trial", model)
	}
	return false
}
