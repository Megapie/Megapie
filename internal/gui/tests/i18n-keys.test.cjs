// Run with Node's test runner; needs no browser. A key written twice in one
// language is a trap: the later one silently wins, so an edit to the first
// does nothing. Every key appears once per language, in i18n.js or in one
// plugin's i18n.js (strings.cjs), never in two of them, and a plugin's
// file says its words in Chinese alone (the English is the key).
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { strings } = require("./strings.cjs");

const assets = path.resolve(__dirname, "../assets");

// A plugin may say its words out of a table of its own with a t of its own
// (Load's words.js: `const W = { key: [zh, en] }`): they are never looked up
// in I18N. wordTable is the one the script at p, src, says its words from.
const wordTable = (p, src) => {
  const own = path.basename(p) === "words.js" ? p : /^import \{[^}]*\bt\b[^}]*\} from "\.\/words\.js";/m.test(src) ? path.join(path.dirname(p), "words.js") : "";
  if (!own) return null;
  const table = fs.readFileSync(own, "utf8"), from = table.indexOf("const W = {");
  assert.ok(from >= 0, `${own} has no table`);
  return new Function(table.slice(from, table.indexOf("\n};", from) + 3) + " return W;")();
};

test("every words file is one the page loads", () => {
  // Routing's moved out of plugins/ (6719a5f8f) and no check read it
  const there = fs.readdirSync(assets, { recursive: true }).filter((f) => path.basename(f) === "i18n.js" && !f.startsWith("vendor")).sort();
  assert.deepEqual(strings().files.map((f) => path.normalize(f.file)).sort(), there);
});

test("no language has a key twice", () => {
  const { files, twice } = strings();
  for (const { file, src } of files) {
    const body = file === "i18n.js" ? src.slice(0, src.indexOf("\n};")) : src;
    let lang, seen;
    body.split("\n").forEach((line, i) => {
      const head = line.match(/^  "?([\w-]+)"?: \{/);
      if (head) return void ((lang = head[1]), (seen = new Map()));
      const key = line.match(/^    ("(?:[^"\\]|\\.)*")\s*:/);
      if (!key || !lang) return;
      if (seen.has(key[1])) twice.push(`${file} ${lang} ${key[1]}: lines ${seen.get(key[1])} and ${i + 1}`);
      else seen.set(key[1], i + 1);
    });
  }
  assert.deepEqual(twice, []);
});

test("the window speaks English and Chinese alone", () => {
  for (const { file, dict } of strings().files) {
    assert.deepEqual(Object.keys(dict), ["zh"], file);
    assert.ok(Object.keys(dict.zh).length, `${file} says nothing`);
  }
});

test("a routing group has one name in Chinese", () => {
  // the page said 路由组 while ten hints still said 路由分组
  const other = [];
  for (const { file, dict } of strings().files)
    for (const says of Object.values(dict.zh)) if (/路由分组/.test(says)) other.push(`${file}: ${says}`);
  assert.deepEqual(other, []);
});

test("a skill has one name in Chinese", () => {
  // 技能 in most texts, Skill in some fifty; the file, the folders and the
  // command keep their names
  const other = [];
  for (const { file, dict } of strings().files)
    for (const says of Object.values(dict.zh))
      if (/(?<![\w./{-])skills?(?![\w./}:-])/i.test(says)) other.push(`${file}: ${says}`);
  assert.deepEqual(other, []);
});

test("a key has one name in Chinese", () => {
  // 密钥 in most texts, Key in some eighty. What stays: a header or URL as
  // it is sent, and a name as the vendor's own page or another app has it.
  const own = [/Bearer <key>/g, /x-goog-api-key/g, /\?key=\{key\}/g, /\/api-keys/g, /(Secret )?Access Key/g, /Management Key/g, /› API Keys/g, /Bring Your Own Key/g,
    /RFC 2119 key words/g, /Magpie 的 Key/g, /Base URL 或 API Key/g, /、Key 设为 \{key\}/g];
  const other = [];
  for (const { file, dict } of strings().files)
    for (const says of Object.values(dict.zh))
      if (/[\u4e00-\u9fff]/.test(says) && /(?<![\w{])keys?(?![\w}])/i.test(own.reduce((s, r) => s.replace(r, ""), says))) other.push(`${file}: ${says}`);
  assert.deepEqual(other, []);
});

test("an allowance window has one name in Chinese", () => {
  const other = [];
  for (const { file, dict } of strings().files)
    for (const says of Object.values(dict.zh)) if (/用量窗口/.test(says)) other.push(`${file}: ${says}`);
  assert.deepEqual(other, []);
});

test("a line about a routing begins with its name", () => {
  const { I18N, files } = strings();
  const src = fs.readFileSync(path.join(assets, "app.js"), "utf8");
  const menu = src.match(/const ROUTINGS = \[([\s\S]+?)\n\];/)[1];
  const names = [...menu.matchAll(/\["[\w-]*", "([^"]+)"/g)].map(m => m[1]);
  assert.deepEqual(names, ["Quota first", "In order", "In turn"]);
  const other = [];
  for (const { file, dict } of files)
    for (const [lang, words] of Object.entries(dict))
      for (const [key, says] of Object.entries(words)) {
        const name = names.find((n) => key.startsWith(n + ": "));
        if (name && !says.startsWith(I18N[lang][name] + ":") && !says.startsWith(I18N[lang][name] + "：")) other.push(`${file} ${lang}: ${says} (${I18N[lang][name]})`);
      }
  assert.deepEqual(other, []);
});

test("a plugin's words are its own", () => {
  // A word the core or another plugin says too belongs in i18n.js: in a
  // plugin's file, it is English wherever that plugin is off, and a
  // word a later change starts saying elsewhere ("Check again", Library's
  // and then Settings' search keys) went untranslated there
  const repo = path.resolve(__dirname, "../../..");
  // Go says to the window only what is in its strings: its settings.Load()
  // and Members []string are no words of the Load page's
  const goStrings = (src) => [...src.matchAll(/\/\/[^\n]*|\/\*[\s\S]*?\*\/|'(?:[^'\\\n]|\\.)+'|"((?:[^"\\\n]|\\.)*)"|`([^`]*)`/g)].map((m) => m[1] ?? m[2] ?? "").filter(Boolean).join("\0");
  assert.equal(goStrings("x := settings.Load() // \"Members\"\nsay(\"Queued \\\"now\\\"\", `raw`, '\"')"), 'Queued \\"now\\"\0raw');
  const texts = [];
  const walk = (d) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, e.name);
      if (e.isDirectory()) {
        // third_party and assets/vendor are vendored code, which says
        // nothing to the window (Mermaid's YAML errors, b57882d10). A dot
        // folder is git's, a worktree's (.claude) or a build's copy of its
        // dependencies (.leandeps): what is in it is no source of magpie's
        if (!e.name.startsWith(".") && !["node_modules", "site", "tests", "testdata", "docs", "third_party", "vendor"].includes(e.name)) walk(p);
      } else if (/\.(go|js|html|css)$/.test(e.name) && e.name !== "i18n.js" && !e.name.endsWith("_test.go")) {
        // a Go test says nothing to the window: claude_image_budget_test.go's
        // "turn i, with an image" turned this red for a day (#6877)
        let text = fs.readFileSync(p, "utf8");
        if (e.name.endsWith(".go")) text = goStrings(text);
        else if (e.name.endsWith(".js") && p.startsWith(assets) && wordTable(p, text)) continue;
        // a comment line says nothing to the window: "(View routing, the …"
        // cites a plugin's words (#5332, #5327, #5426, #5482)
        if (e.name.endsWith(".js")) text = text.split("\n").filter((l) => !/^\s*\/\//.test(l)).join("\n");
        // nor does a CSS comment: app.css's note on privacymodel.js's rows
        // cited "Read images with a local model" and turned this red (#10688)
        if (e.name.endsWith(".css")) text = text.replace(/\/\*[\s\S]*?\*\//g, "");
        texts.push([p, text]);
      }
    }
  };
  walk(repo);
  // a vendor folder is left out by its name, not a substring of the path:
  // vendorrows.js is magpie's own and says its words to the window
  const read = (f) => texts.some(([p]) => p === path.join(repo, f));
  assert.ok(read("internal/gui/assets/app.js") && read("internal/gui/assets/vendorrows.js") && !read("internal/gui/assets/vendor/temml/temml.min.js"), "the walk reads MegaPie's own scripts and no vendored one");
  // said whole: a string, or an element's text, that is the word. A
  // comment's "fetchClaudeRuns asks" doesn't say Library's "Runs as"
  // (#3897), nor "Load more", a key of its own, Load's "Load"
  const said = (s, w) => {
    for (let i = s.indexOf(w); i >= 0; i = s.indexOf(w, i + 1)) {
      let a = i - 1, b = i + w.length;
      while (/\s/.test(s[a] ?? "")) a--;
      while (/\s/.test(s[b] ?? "")) b++;
      if (/["'`>\0]/.test(s[a] ?? "\0") && /["'`<\0]/.test(s[b] ?? "\0")) return true;
    }
    return false;
  };
  assert.deepEqual(['t("Load")', "<b data-t>\n  Load\n</b>", "x: 'Load'", "Load", 't("Load more")', "settings.Load()", '"Load: "'].map((s) => said(s, "Load")), [true, true, true, true, false, false, false]);
  const shared = [];
  for (const { file, dict } of strings().files.slice(1)) {
    // a plugin's own are its page and its server, the Go package that
    // declares its id
    const id = path.basename(path.dirname(file)), declares = new RegExp(`\\b(?:ID:|const id =) "${id}"`);
    const own = [path.join(assets, path.dirname(file)) + path.sep];
    for (const d of fs.readdirSync(path.join(repo, "plugins"), { withFileTypes: true }))
      if (d.isDirectory() && fs.readdirSync(path.join(repo, "plugins", d.name)).some((f) => f.endsWith(".go") && !f.endsWith("_test.go") && declares.test(fs.readFileSync(path.join(repo, "plugins", d.name, f), "utf8")))) own.push(path.join(repo, "plugins", d.name) + path.sep);
    const rest = texts.filter(([p]) => !own.some((d) => p.startsWith(d)));
    for (const k of Object.keys(dict.zh)) {
      const at = rest.find(([, s]) => said(s, k) || said(s, JSON.stringify(k).slice(1, -1)));
      if (at) shared.push(`${file} ${JSON.stringify(k)}: ${path.relative(repo, at[0])} says it too`);
    }
  }
  assert.deepEqual(shared, []);
});

test("every word the window says has a key", () => {
  // Usage's empty Sessions text kept "Codex's, OpenCode's" after i18n.js's
  // key gained Hermes, so it showed in English in every language (Outvi V)
  const { zh } = strings().I18N, files = [];
  const walk = (d) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, e.name);
      // vendored code has its own words, not the window's
      if (e.isDirectory()) { if (e.name !== "vendor") walk(p); }
      else if (e.name.endsWith(".js") && e.name !== "i18n.js") files.push(p);
    }
  };
  walk(assets);
  const read = (f) => files.includes(path.join(assets, f));
  assert.ok(read("app.js") && read("vendorrows.js") && read("routing/client.js") && !read("vendor/temml/temml.min.js"), "the walk reads MegaPie's own scripts and no vendored one");
  const english = new Set(["magpie", "ID"]), missing = [];
  for (const f of files) {
    const src = fs.readFileSync(f, "utf8"), re = /\bt\(\s*"((?:[^"\\]|\\.)*)"\s*[,)]/g, table = wordTable(f, src);
    for (const [k, says] of Object.entries(table || {})) if (says.length !== 2 || !says.every((s) => typeof s === "string") || !says.join("").trim()) missing.push(`${path.relative(assets, f)}'s table says ${k} in one language alone`);
    for (let m; (m = re.exec(src)); ) {
      const k = JSON.parse(`"${m[1]}"`);
      if (!(table ? Object.hasOwn(table, k) : k in zh) && !english.has(k)) missing.push(`${path.relative(assets, f)}:${src.slice(0, m.index).split("\n").length} ${JSON.stringify(k)}`);
    }
  }
  assert.deepEqual(missing, []);
});
