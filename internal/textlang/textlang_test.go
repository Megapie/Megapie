package textlang

import "testing"

func TestOfEachLanguage(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"为什么 parse 会 panic？帮我看看 src/parser.rs", ZH},
		{"為什麼 parse 會 panic？幫我看看這個問題", ZH},
		{"why does parse panic? please check it and fix the bug", EN},
		// mixed: a Chinese ask with English code and errors around it
		{"fn parse(s: &str) -> Ast { todo!() } thread 'main' panicked at src/parser.rs:3 not yet implemented\n修一下", ZH},
		// an English ask quoting one Chinese name isn't Chinese
		{"rename the 张 field to name, and the Straße column too", EN},
		// languages magpie doesn't speak are answered in English, Han or not
		{"parse がパニックするのはなぜですか？見てください", EN},
		{"parse 解析器が落ちる原因を調べて", EN},
		{"parse가 왜 패닉하나요? 確認해 주세요", EN},
		{"Warum stürzt parse ab? Kannst du das bitte prüfen und es nicht löschen", EN},
		// one kana in a Chinese shop's name leaves the text Chinese
		{"查询奈雪の茶的门店和菜单", ZH},
		{"", EN},
		{"   \n ", EN},
		{"🙂 123 {}", EN},
	} {
		if got := Of(c.text); got != c.want {
			t.Errorf("Of(%q) = %s, want %s", c.text, got, c.want)
		}
	}
}
