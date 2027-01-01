package library

import (
	"slices"
	"strings"
	"sync"

	"github.com/yetone/magpie/internal/lazyre"
)

var plainWord = lazyre.New(`^[A-Za-z0-9_./:@%+,-]+$`)

// ---- the plugins installed -----------------------------------------------------

// pluginParts is what a plugin's files say of it beside the items the
// Library has of it.
type pluginParts struct {
	whole  bool         // it can go to an agent as its folder (nativeWhole)
	claude []ClaudePart // what Claude Code alone runs of it, given it whole
	left   []PluginLeft // what no agent is given
}

// given is what Claude Code runs of them and what is left out, with the
// plugin given to it whole or not.
func (p pluginParts) given(whole bool) (claude []ClaudePart, left []PluginLeft) {
	left = slices.Clone(p.left)
	if whole {
		return p.claude, left
	}
	for _, c := range p.claude {
		what := c.Kind + " " + c.Name
		if !leftNamed(left, what) {
			left = append(left, PluginLeft{What: what, Why: wholeOnly})
		}
	}
	return nil, left
}

func leftNamed(ls []PluginLeft, what string) bool {
	return slices.ContainsFunc(ls, func(x PluginLeft) bool { return x.What == what })
}

var pluginPartsRead sync.Map

func partsOfPlugin(b *Plugin) (pluginParts, bool) {
	if b.Pending {
		return pluginParts{}, false // not fetched here yet
	}
	dir := pluginDir(b.Name)
	key := dir + "\x00" + nativeToken(b)
	if v, ok := pluginPartsRead.Load(key); ok {
		return v.(pluginParts), true
	}
	pl, err := readPlugin(dir, b.Name, b.Name, nil)
	if err != nil {
		return pluginParts{}, false // read again the next time
	}
	pluginPartsRead.Store(key, pl.pluginParts)
	return pl.pluginParts, true
}

func partArgs(hm map[string]any) ([]string, bool) {
	list, ok := hm["args"].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func partLine(hm map[string]any) string {
	cmd, _ := hm["command"].(string)
	args, _ := partArgs(hm)
	if strings.TrimSpace(cmd) == "" || len(args) == 0 {
		return cmd
	}
	for _, a := range args {
		if !plainWord.MatchString(a) {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		cmd += " " + a
	}
	return cmd
}
