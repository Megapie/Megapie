package provider

import (
	"testing"
)

func patternMatches(p, id string) bool {
	r, err := compileRule(p)
	return err == nil && r.ids.MatchString(id)
}

func TestPatternSyntax(t *testing.T) {
	for _, c := range []struct {
		p, id string
		ok    bool
	}{
		{"openrouter/*:free", "openrouter/meta/llama-4:free", true},
		{"openrouter/*:free", "openrouter/meta/llama-4", false},
		{"*-free", "opencode-zen/grok-code-free", true},
		{"opencode-zen/*", "opencode-zen/x", true},
		{"opencode-zen/*", "opencode/x", false},
		{"OpenRouter/*", "openrouter/x", true},
		{"re:openrouter/.*:(free|beta)", "openrouter/x:beta", true},
		{"re:openrouter/x", "openrouter/xy", false},
		{"a.b*", "axb-1", false},
	} {
		if got := patternMatches(c.p, c.id); got != c.ok {
			t.Errorf("%s ~ %s: %v", c.p, c.id, got)
		}
	}
	if IsPattern("openrouter/x:free") || !IsPattern("re:x") || !IsPattern("x*") {
		t.Error("IsPattern")
	}
}

// A re: pattern matches in any case as a glob does, for a group and for a
// provider's auto-include rules alike (both compile through
// compilePattern), and (?-i) inside it makes case matter again.
func TestRegexpPatternIgnoresCase(t *testing.T) {
	for _, c := range []struct {
		p, id string
		ok    bool
	}{
		{"re:openrouter/.*:(free|beta)", "OpenRouter/Meta/Llama-4:FREE", true},
		{"re:GPT-.*", "gpt-5.5", true},
		{"re:gpt-.*", "GPT-5.5", true},
		{"re:(?-i)gpt-.*", "GPT-5.5", false},
		{"re:(?-i)gpt-.*", "gpt-5.5", true},
		{"re:openrouter/(?-i)x", "OPENROUTER/x", true},
		{"re:openrouter/(?-i)x", "openrouter/X", false},
	} {
		if got := patternMatches(c.p, c.id); got != c.ok {
			t.Errorf("%s ~ %s: %v, want %v", c.p, c.id, got, c.ok)
		}
	}
}

// A re: pattern Go's regexp can't read, a lookahead (maer8824 on Discord:
// glm but not flash), is read as the GUI's preview reads it, so the group
// saves and matches what the preview showed. One Go reads keeps Go's
// reading, and one neither reads is still refused.
func TestRegexpPatternLookahead(t *testing.T) {
	for _, c := range []struct {
		p, id string
		ok    bool
	}{
		{"re:(?!.*flash).*glm.*", "zhipu/glm-4.6", true},
		{"re:(?!.*flash).*glm.*", "zhipu/GLM-4.5-Flash", false},
		{"re:.*glm(?=-4)", "zhipu/glm-4", false},
		{"re:(?-i)(?!.*Flash).*glm.*", "z/glm-flash", true},
		{"re:.*(?<!-air)", "z/glm-4.5-air", false},
		{"re:.*(?<!-air)", "z/glm-4.5", true},
	} {
		if got := patternMatches(c.p, c.id); got != c.ok {
			t.Errorf("%s ~ %s: %v, want %v", c.p, c.id, got, c.ok)
		}
	}
	if _, err := CleanPattern("re:(?!.*flash).*glm.*"); err != nil {
		t.Errorf("lookahead refused: %v", err)
	}
	if _, err := CleanPattern("re:(unclosed"); err == nil {
		t.Error("an unreadable pattern was kept")
	}
}

// A free: rule is said as a pattern and kept as typed, magpie/ and spaces
// trimmed; one naming nothing, or free: twice, is refused.
func TestFreeRuleSyntax(t *testing.T) {
	if !IsPattern("free:workbuddy/hy3") || !IsPattern("free:re:workbuddy/hy.*") {
		t.Error("IsPattern")
	}
	if got, err := CleanPattern(" free: magpie/workbuddy/* "); err != nil || got != "free:workbuddy/*" {
		t.Fatalf("clean: %q %v", got, err)
	}
	for _, p := range []string{"free:", "free: ", "free:free:x/*", "free:re:x/(a"} {
		if _, err := CleanPattern(p); err == nil {
			t.Errorf("%q taken", p)
		}
	}
	if !patternMatches("free:workbuddy/*", "workbuddy/hy3") || patternMatches("free:workbuddy/*", "cline/hy3") {
		t.Error("PatternMatches over a free rule's scope")
	}
}
