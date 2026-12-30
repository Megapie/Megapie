package gui

import (
	"bytes"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MoeForge/moejs"

	"github.com/yetone/magpie/internal/settings"
)

// wordsFiles are the files of words the page loads, i18n.js first, as
// index.html names them.
func wordsFiles(t *testing.T) []string {
	t.Helper()
	page, err := fs.ReadFile(staticFS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range regexp.MustCompile(`src="([^"]*i18n\.js)"`).FindAllSubmatch(page, -1) {
		names = append(names, string(m[1]))
	}
	if strings.Join(names, ",") != "i18n.js,plugins/library/i18n.js,routing/i18n.js,plugins/usage/i18n.js" {
		t.Fatalf("the page's words files: %q", names)
	}
	return names
}

// readWords runs scripts as a page does and gives the words it has then,
// by language, and which of them it says it has. A word said twice in a
// language fails the test, as the page logs it (kernel.js strings).
func readWords(t *testing.T, scripts ...[]byte) (map[string]map[string]string, []string) {
	t.Helper()
	rt := moejs.NewRuntime(moejs.Options{})
	run := func(name, src string) {
		script, err := moejs.CompileScript(name, src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := rt.RunScript(script); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	run("before", `
		var twice = [], written = [];
		var window = {}, navigator = { language: "en" }, location = { search: "" };
		var URLSearchParams = function () { return { get() { return null; } }; };
		var document = { readyState: "loading", write(s) { written.push(s); } };
		var magpie = { strings(dict) {
			for (const [lang, words] of Object.entries(dict)) {
				const to = (I18N[lang] ||= {});
				for (const [k, v] of Object.entries(words)) { if (k in to) twice.push(lang + " " + k); else to[k] = v; }
			}
		} };`)
	for i, s := range scripts {
		run("words"+string(rune('0'+i)), string(s))
	}
	script, err := moejs.CompileScript("after", `({ words: I18N, here: [...wordsHere], twice, written })`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := rt.RunScript(script)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Words   map[string]map[string]string `json:"words"`
		Here    []string                     `json:"here"`
		Twice   []string                     `json:"twice"`
		Written []string                     `json:"written"`
	}
	if err := rt.Unmarshal(v, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Twice) > 0 || len(out.Written) > 0 {
		t.Fatalf("said twice: %q, written: %q", out.Twice, out.Written)
	}
	return out.Words, out.Here
}

// A page is given its own language's words alone, for the window's memory
// (#2278): each words file asked for in Chinese says exactly what the whole
// file says, in English it has no words, its code the same, and words.js,
// what a page switched to Chinese asks for, says the Chinese of every file.
func TestWordsInOneLanguage(t *testing.T) {
	names := wordsFiles(t)
	var whole [][]byte
	size := 0
	for _, n := range names {
		b, err := fs.ReadFile(staticFS(), n)
		if err != nil {
			t.Fatal(err)
		}
		whole = append(whole, b)
		size += len(b)
	}
	all, here := readWords(t, whole...)
	langs := append([]string{"en"}, wordLangs...)
	if !slices.Equal(here, langs) || len(all) != len(wordLangs) {
		t.Fatalf("the whole files have %q, the page's languages are %q", here, langs)
	}
	for _, lang := range langs {
		var parts [][]byte
		n := 0
		for _, name := range names {
			b, ok := wordsOf(name, lang)
			if !ok {
				t.Fatalf("no %s in %s", name, lang)
			}
			parts = append(parts, b)
			n += len(b)
		}
		got, here := readWords(t, parts...)
		if lang == "en" {
			if len(got) != 0 || !slices.Equal(here, []string{"en"}) {
				t.Errorf("a page in English has words in %d languages, says %q", len(got), here)
			}
		} else if len(got) != 1 || !maps.Equal(got[lang], all[lang]) || !slices.Equal(here, []string{"en", lang}) {
			t.Errorf("a page in %s has words in %d languages, %d of the %d it reads in, says %q", lang, len(got), len(got[lang]), len(all[lang]), here)
		}
		if lang == "en" && n*3 > size {
			t.Errorf("a page in English loads %d bytes of words of %d", n, size)
		}
		// the code after the words, untouched
		mark := []byte("\nconst wordsHere = ")
		if code := whole[0][bytes.Index(whole[0], mark):]; !bytes.HasSuffix(parts[0], code) {
			t.Errorf("i18n.js in %s changed its code", lang)
		}
		if lang == "en" {
			continue
		}
		// from a page in English, switched to it
		en := make([][]byte, 0, len(names)+1)
		for _, name := range names {
			b, _ := wordsOf(name, "en")
			en = append(en, b)
		}
		late, ok := wordsOf(allWords, lang)
		if !ok {
			t.Fatalf("no %s in %s", allWords, lang)
		}
		got, here = readWords(t, append(en, late)...)
		if len(got) != 1 || !maps.Equal(got[lang], all[lang]) || !slices.Equal(here, []string{"en", lang}) {
			t.Errorf("a page switched to %s has %d of its %d words, says %q", lang, len(got[lang]), len(all[lang]), here)
		}
	}
}

// Words files as Windows' git may write them, and one whose last block has
// no comma, are cut the same.
func TestWordsCutAtTheirBlocks(t *testing.T) {
	other := "  other: {\n    zh: {\n    b: 1,\n    },\n  },\n"
	for name, c := range map[string]struct{ head, words, tail string }{
		"first": {"f({\n  zh: {\n", "    \"a\": \"甲\",\n    \"  },\": \"}\",\n", "  },\n" + other + "});\n"},
		"last":  {"f({\n" + other + "  zh: {\n", "    \"  },\": \"}\",\n    \"a\": \"甲\"\n", "  }\n});\n"},
	} {
		for end, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			as := func(s string) string { return strings.ReplaceAll(s, "\n", eol) }
			in := []byte(as(c.head + c.words + c.tail))
			if got := string(inOneLang(in, "zh")); got != string(in) {
				t.Errorf("%s, %s in zh: %q, want it whole", name, end, got)
			}
			if got, want := string(inOneLang(in, "en")), as("f({\n"+other+"});\n"); got != want {
				t.Errorf("%s, %s in en: %q, want %q", name, end, got, want)
			}
			if got := string(blockOf(in, "zh")); got != as(c.words) {
				t.Errorf("%s, %s: the block is %q, want %q", name, end, got, as(c.words))
			}
			if got := blockOf(in, "other"); got != nil {
				t.Errorf("%s, %s: a block that is no language's: %q", name, end, got)
			}
		}
	}
}

// saveLang sets Settings' language.
func saveLang(t *testing.T, lang string) {
	t.Helper()
	s := settings.Load()
	s.Lang = lang
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
}

// readerIn is a request for path by a browser whose first language is lang
// ("" sends none).
func readerIn(path, lang string) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	if lang != "" {
		r.Header.Set("Accept-Language", lang)
	}
	return r
}

// The page is taken to read in the language i18n.js picks: ?locale=, then
// Settings', then the browser's first, then the system's.
func TestPageReadsIn(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	was := systemLangOnce
	t.Cleanup(func() { systemLangOnce = was })
	systemLangOnce = func() string { return "zh-Hans-CN" }
	for _, c := range []struct{ lang, path, browser, want string }{
		{"", "/", "", "zh"},
		{"system", "/", "", "zh"},
		{"system", "/", "en-US,zh;q=0.9", "en"},
		{"", "/", "zh-TW;q=1, en;q=0.8", "zh"},
		{"", "/", "zh-CN,zh", "zh"},
		{"", "/", "fr-FR,zh;q=0.7", "en"},
		{"zh", "/", "en", "zh"},
		{"en", "/", "", "en"},
		{"en", "/?locale=zh", "en", "zh"},
		{"en", "/?locale=system", "zh-CN", "zh"},
		{"zh", "/?locale=xx", "zh-CN", "en"},
	} {
		saveLang(t, c.lang)
		if got := readsIn(readerIn(c.path, c.browser)); got != c.want {
			t.Errorf("%s set to %q, a browser in %q: %q, want %q", c.path, c.lang, c.browser, got, c.want)
		}
	}
}

// The page names each words file in the reader's language alone, at an
// address that answers just that and is kept for good; the same file asked
// for with no language, or one there isn't, is whole as before, and another
// version's address isn't kept.
func TestPageNamesItsLanguagesWords(t *testing.T) {
	allPageClients(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	srv := webPageHandler(t, webHost{}, nil)
	get := func(r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		return rec
	}
	names := wordsFiles(t)
	tag := regexp.MustCompile(`src="((?:[^"?]*/)?i18n\.js)(\?[^"]*)"`)
	tags := map[string]bool{}
	for _, lang := range []string{"en", "zh"} {
		page := get(readerIn("/", lang))
		if v := strings.Join(page.Header().Values("Vary"), ","); !strings.Contains(v, "Accept-Language") {
			t.Errorf("the page differs by Accept-Language, Vary is %q", v)
		}
		if e := page.Header().Get("ETag"); e == "" || tags[e] {
			t.Errorf("the page in %s has ETag %q, another language's", lang, e)
		} else {
			tags[e] = true
		}
		found := tag.FindAllStringSubmatch(page.Body.String(), -1)
		if len(found) != len(names) {
			t.Fatalf("the page in %s names %d words files of %d", lang, len(found), len(names))
		}
		for i, m := range found {
			if m[1] != names[i] || !strings.HasSuffix(m[2], "&l="+lang) {
				t.Errorf("the page in %s names %s%s", lang, m[1], m[2])
			}
			want, _ := wordsOf(names[i], lang)
			rec := get(httptest.NewRequest("GET", "/"+m[1]+m[2], nil))
			if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), want) || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
				t.Errorf("%s%s: %d, %d bytes of %d, %v", m[1], m[2], rec.Code, rec.Body.Len(), len(want), rec.Header())
			}
			old := get(httptest.NewRequest("GET", "/"+m[1]+"?v=0123456789ab&l="+lang, nil))
			if old.Code != 200 || old.Header().Get("Cache-Control") != "no-cache" {
				t.Errorf("%s at another version's address: %d, %v", m[1], old.Code, old.Header())
			}
			again := httptest.NewRequest("GET", "/"+m[1]+"?l="+lang, nil)
			again.Header.Set("If-None-Match", rec.Header().Get("ETag"))
			if rec := get(again); rec.Code != http.StatusNotModified {
				t.Errorf("%s in %s, had already: %d", m[1], lang, rec.Code)
			}
		}
		late := get(httptest.NewRequest("GET", "/words.js?l="+lang, nil))
		if want, ok := wordsOf(allWords, lang); ok && (late.Code != 200 || !bytes.Equal(late.Body.Bytes(), want)) || !ok && late.Code != 404 {
			t.Errorf("words.js in %s: %d, %d bytes", lang, late.Code, late.Body.Len())
		}
	}
	whole, err := fs.ReadFile(staticFS(), "i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/i18n.js", "/i18n.js?l=fr", "/i18n.js?l="} {
		if rec := get(httptest.NewRequest("GET", path, nil)); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), whole) {
			t.Errorf("%s: %d, %d bytes of %d", path, rec.Code, rec.Body.Len(), len(whole))
		}
	}
	for _, path := range []string{"/words.js", "/words.js?l=fr", "/words.js?l=en"} {
		if rec := get(httptest.NewRequest("GET", path, nil)); rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

// Every line of the words a page in English is spared is asked whether it
// ends them: none of them becomes a string for it.
func TestWordsEndMakesNoString(t *testing.T) {
	word := []byte("    \"Add a provider\": \"" + strings.Repeat("添加供应商 ", 40) + "\",\n")
	for l, want := range map[string]bool{"  },\n": true, "  }\n": true, "  },\r\n": true, "  }": true, string(word): false, "  }, x\n": false, "    },\n": false, "\n": false} {
		if got := wordsEnd([]byte(l)); got != want {
			t.Errorf("wordsEnd(%q) = %v", l, got)
		}
	}
	if n := testing.AllocsPerRun(100, func() { wordsEnd(word) }); n != 0 && !raceOn {
		t.Errorf("a word's line allocates %v times", n)
	}
}
