package provider

import (
	"regexp"
	"strings"
	"testing"
)

func TestSlugMatchesRegex(t *testing.T) {
	re := regexp.MustCompile(`[^a-z0-9]+`)
	cases := []string{
		"",
		"openai",
		"gpt-5-4-mini",
		"Claude 3.7 Sonnet (Thinking)",
		"---foo---bar---",
		"___A__B_1_2___",
		"auto/deepseek-r1:free",
		"中文模型-v2.0",
		"kelvin-\u212a-test",
		"longs-\u017f-test",
		strings.Repeat("AbC_123!", 20),
	}
	for _, in := range cases {
		want := strings.Trim(re.ReplaceAllString(strings.ToLower(in), "-"), "-")
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if Slug("claude-sonnet-4-5") != "claude-sonnet-4-5" {
			t.Fatal("mismatch")
		}
	}); allocs != 0 {
		t.Errorf("canonical Slug allocated %.1f times, want 0", allocs)
	}
}

func BenchmarkGroupMatchGlob(b *testing.B) {
	pats := []string{"openrouter/*:free", "anthropic/claude-*-4*", "openai/gpt-*", "google/gemini-*-flash*"}
	ids := []string{
		"deepseek/deepseek-chat",
		"xai/grok-4",
		"anthropic/claude-sonnet-4-5",
		"openrouter/qwen/qwen3-coder:free",
		"openai/gpt-5.4-mini",
		"mistral/mistral-large-latest",
	}
	b.Run("compileAndMatch", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			hits := 0
			for _, p := range pats {
				m, err := compilePattern(p)
				if err != nil {
					b.Fatal(err)
				}
				for _, id := range ids {
					if m.MatchString(id) {
						hits++
					}
				}
			}
			if hits != 3 {
				b.Fatalf("hits=%d", hits)
			}
		}
	})
	ms := make([]matcher, len(pats))
	for i, p := range pats {
		m, err := compilePattern(p)
		if err != nil {
			b.Fatal(err)
		}
		ms[i] = m
	}
	b.Run("matchOnly", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			hits := 0
			for _, m := range ms {
				for _, id := range ids {
					if m.MatchString(id) {
						hits++
					}
				}
			}
			if hits != 3 {
				b.Fatalf("hits=%d", hits)
			}
		}
	})
}

func TestGroupMatchGlobMatchesRegexp(t *testing.T) {
	pats := []string{
		"openrouter/*:free",
		"anthropic/claude-*-4*",
		"openai/gpt-*",
		"a?b+c.(d)[e]*",
		"*",
		"**",
		"a*b",
		"a*\nb",
		"a*b\nc",
		"a*\nb\nc",
		"k*s",
		"exact/model",
	}
	ids := []string{
		"openrouter/foo/bar:FREE",
		"openrouter/foo\nbar:free",
		"anthropic/Claude-Sonnet-4-5",
		"a?b+c.(d)[e]xyz",
		"axb+c.(d)[e]xyz",
		"",
		"a\nb",
		"ax\nb",
		"abxb\nc",
		"a\nb\nc",
		"a\nb\nb\nc",
		"\u212afoo\u017f",
		"EXACT/MODEL",
	}
	for _, p := range pats {
		re := compileGlobRegexp(p)
		m, err := compilePattern(p)
		if err != nil {
			t.Fatalf("compilePattern(%q): %v", p, err)
		}
		for _, id := range ids {
			want := re.MatchString(id)
			if got := m.MatchString(id); got != want {
				t.Errorf("compilePattern(%q).MatchString(%q) = %v, want %v", p, id, got, want)
			}
			if got := patternMatches(p, id); got != want {
				t.Errorf("patternMatches(%q, %q) = %v, want %v", p, id, got, want)
			}
			if got := patternMatches(FreePrefix+p, id); got != want {
				t.Errorf("patternMatches(free:%q, %q) = %v, want %v", p, id, got, want)
			}
		}
	}
}
