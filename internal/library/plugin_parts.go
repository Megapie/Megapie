package library

import (
	"strings"
	"sync"

	"github.com/yetone/magpie/internal/lazyre"
)

var plainWord = lazyre.New(`^[A-Za-z0-9_./:@%+,-]+$`)

// ---- the plugins installed -----------------------------------------------------

type pluginParts struct {
	whole  bool
	claude []ClaudePart
	left   []PluginLeft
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
	r := pluginParts{whole: pl.whole, claude: pl.claude, left: pl.left}
	pluginPartsRead.Store(key, r)
	return r, true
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
