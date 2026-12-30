package agent

import (
	"fmt"
	"os"

	"github.com/yetone/magpie/internal/edit"
)

func agentHomeDir(home string) string {
	if home != "" {
		return home
	}
	h, _ := os.UserHomeDir()
	return h
}

const (
	ClaudeCache    = "cache_ttl"
	ClaudeSubCache = "subagent_cache_ttl"
)

type CacheSetting struct {
	Value, Locked string
}

func cacheKeys(knob string) (string, string, error) {
	switch knob {
	case ClaudeCache:
		return "promptCacheTtl", "CLAUDE_CODE_PROMPT_CACHE_TTL", nil
	case ClaudeSubCache:
		return "subagentPromptCacheTtl", "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL", nil
	default:
		return "", "", fmt.Errorf("Claude Code has no prompt cache %q", knob)
	}
}

func ClaudeCacheValue(home, knob string) (CacheSetting, error) {
	path := claudeSettingsFile(home)
	key, variable, err := cacheKeys(knob)
	if err != nil {
		return CacheSetting{}, err
	}
	for _, k := range []string{"FORCE_PROMPT_CACHING_5M", variable} {
		v, _ := edit.GetJSON(path, "env."+k)
		if v == "" {
			v = os.Getenv(k)
		}
		if v == "" || v == "0" || v == "false" {
			continue
		}
		if k == "FORCE_PROMPT_CACHING_5M" {
			v = "5m"
		}
		return CacheSetting{Value: v, Locked: k}, nil
	}
	v, _ := edit.GetJSON(path, key)
	if v == "auto" {
		v = ""
	}
	return CacheSetting{Value: v}, nil
}

func ClaudeCacheSet(home, knob, value string) error {
	path := claudeSettingsFile(home)
	key, _, err := cacheKeys(knob)
	if err != nil {
		return err
	}
	if value != "" && value != "5m" && value != "1h" {
		return fmt.Errorf("the cache is kept 5m or 1h, not %q", value)
	}
	cur, err := ClaudeCacheValue(home, knob)
	if err != nil {
		return err
	}
	if cur.Locked != "" {
		return fmt.Errorf("%s=%s is set and comes before the setting: take it out first", cur.Locked, cur.Value)
	}
	if value == "" {
		if _, ok := edit.GetJSON(path, key); !ok {
			return nil
		}
		return edit.DelJSON(path, key)
	}
	return edit.SetJSON(path, edit.KV{Path: key, Value: value})
}
