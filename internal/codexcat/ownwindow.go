package codexcat

import (
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

// OwnWindow is the window Codex lists for this model in its current account.
func OwnWindow(id string) int {
	if strings.HasPrefix(id, "group/") || !openAIModel(id) {
		return 0
	}
	slug := strings.ToLower(id[strings.LastIndex(id, "/")+1:])
	// Codex matches dated snapshots by the longest slug prefix
	// (codex-rs/models-manager, find_model_by_longest_prefix).
	best, window := 0, 0
	for _, m := range catalog.CodexShared() {
		if m.Context <= 0 || m.ID == "" {
			continue
		}
		if prefix := strings.ToLower(m.ID); len(prefix) >= best && strings.HasPrefix(slug, prefix) {
			best, window = len(prefix), m.Context
		}
	}
	return window
}

// Working is where magpie has Codex compact a conversation on model id, of
// a window of c tokens, when neither the model nor its provider sets a
// threshold: Long conversations' (st.Working). Its default, the working
// window, is the 272K Codex holds OpenAI's models to, so an OpenAI model
// Codex holds to more (GPT-6.1 Terra's 500K) is held to that window, never
// above c. A size the user set (CompactAt) or Full window is as they set it.
func Working(st settings.Settings, id string, c int) int {
	w := st.Working(c)
	if st.FullContext || st.CompactAt > 0 {
		return w
	}
	if n := OwnWindow(id); n > w {
		return min(c, n)
	}
	return w
}

// unknownWorking is Working for a model whose window magpie doesn't know:
// Long conversations' threshold, which by default is the window Codex's
// own catalog holds an OpenAI model to when that is more.
func unknownWorking(st settings.Settings, id string) int {
	w := st.Compact()
	if w > 0 && st.CompactAt == 0 {
		w = max(w, OwnWindow(id))
	}
	return w
}
