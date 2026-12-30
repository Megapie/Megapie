// Run with Node's test runner and Playwright on the module path; see README.md.
// The window speaks English and Chinese alone. Every Chinese string keeps
// the {placeholders} and tags of its English key. Any Chinese system reads
// in Chinese and every other in English, a language picked in Settings
// before it; Settings › Language offers the two and the system's, whole, on
// a wide and a narrow window. The gateway's key page (/me) has every
// sentence in both and picks by the browser's language the same way.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { strings, marks } = require("./strings.cjs");
const { reach } = require("./reader.cjs");
const playwright = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const keyPage = fs.readFileSync(path.resolve(__dirname, "../../gateway/keypage.html"), "utf8");
const engines = process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"];

test("a Chinese string keeps its English key's placeholders and tags", () => {
  const { I18N } = strings();
  const off = [];
  for (const [k, says] of Object.entries(I18N.zh)) {
    assert.ok(typeof says === "string" && says.trim(), `nothing in Chinese for ${JSON.stringify(k)}`);
    if (marks(says).join() !== marks(k).join()) off.push(`${JSON.stringify(k)}: ${says}`);
  }
  assert.deepEqual(off, []);
});

test("the key page says every sentence in both languages", () => {
  const src = keyPage.slice(keyPage.indexOf("const STR = {"));
  const STR = new Function(src.slice(0, src.indexOf("\n};") + 3) + " return STR;")();
  assert.deepEqual(Object.keys(STR), ["en", "zh"]);
  assert.deepEqual(Object.keys(STR.zh).sort(), Object.keys(STR.en).sort());
  for (const [k, says] of Object.entries(STR.zh)) assert.deepEqual(marks(says), marks(STR.en[k]), `${k}: ${says}`);
  const used = new Set([...keyPage.matchAll(/data-t="(\w+)"/g)].map((m) => m[1]));
  assert.ok(used.size > 5, `the page's own words are read: ${[...used]}`);
  assert.deepEqual([...used].filter((k) => !(k in STR.en)), [], "a word the page asks for and neither language has");
});

function serve(lang) {
  const settings = { lang, theme: "light" };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/me") return r.fulfill({ contentType: "text/html", body: keyPage });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme: "light", web: true })};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/gateway/trace") return url.searchParams.get("wait") ? new Promise(() => {}) : json({ mine: true, now: new Date().toISOString(), seq: 0, totals: {}, routes: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    if (!fs.existsSync(file)) return r.fulfill({ status: 404, body: "" });
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return r.fulfill({ body: fs.readFileSync(file), contentType });
  };
}

async function open(browser, lang, sys, at = "/", width = 1000) {
  const page = await (await browser.newContext({ locale: sys, viewport: { width, height: 760 } })).newPage();
  page.setDefaultTimeout(8000);
  page.setDefaultNavigationTimeout(60000);
  await page.route("**/*", serve(lang));
  await page.goto("http://magpie.test" + at);
  return page;
}

for (const engine of engines) {
  test(`${engine}: a Chinese system reads in Chinese, any other in English, the language picked first`, { timeout: 120000 }, async () => {
    const browser = await playwright[engine].launch();
    try {
      for (const [lang, sys, want] of [
        ["zh", "en-US", "zh"], ["system", "zh-CN", "zh"], ["system", "zh-TW", "zh"], ["system", "zh-HK", "zh"],
        ["en", "zh-CN", "en"], ["system", "en-US", "en"], ["system", "ja-JP", "en"], ["system", "de-DE", "en"],
      ]) {
        const page = await open(browser, lang, sys), at = `${lang} on ${sys}`;
        await page.waitForFunction(() => typeof locale === "string" && document.querySelector("#nav button[data-view=providers]")?.textContent.trim());
        const got = await page.evaluate(() => ({
          html: document.documentElement.lang,
          nav: ["providers", "groups", "usage"].map((v) => document.querySelector(`#nav button[data-view=${v}]`).textContent.trim()),
          units: (chineseUnits = true, [fmtN(133000000), fmtN(68100)]),
        }));
        assert.equal(got.html, want === "zh" ? "zh-CN" : "en", at);
        assert.deepEqual(got.nav, want === "zh" ? ["供应商", "路由组", "用量"] : ["Providers", "Routing groups", "Usage"], at);
        assert.deepEqual(got.units, want === "zh" ? ["1.33 亿", "6.8 万"] : ["133M", "68.1K"], at);
        await page.close();
      }
      for (const [sys, title] of [["zh-CN", "你的网关密钥"], ["zh-TW", "你的网关密钥"], ["en-GB", "Your gateway key"], ["ja-JP", "Your gateway key"]]) {
        const page = await open(browser, "system", sys, "/me");
        assert.equal(await page.locator("#signin h1").textContent(), title, `the key page on ${sys}`);
        await page.close();
      }
    } finally { await browser.close(); }
  });

  test(`${engine}: Settings › Language offers the two languages and the system's, none cut short`, { timeout: 120000 }, async () => {
    const browser = await playwright[engine].launch();
    try {
      for (const width of [1000, 440]) {
        const page = await open(browser, "zh", "en-US", "/", width);
        await page.locator("#prefs").click();
        const pick = page.locator("#langPick");
        await pick.locator("span").first().waitFor();
        await reach(page, pick);
        const fit = await pick.evaluate((b) => {
          const row = b.closest(".row").getBoundingClientRect(), box = b.getBoundingClientRect(), name = b.querySelector("span");
          return { shown: b.textContent, inside: box.left >= row.left && box.right <= row.right + 0.5, cut: name.scrollWidth > name.clientWidth + 1, sideways: document.documentElement.scrollWidth > innerWidth };
        });
        assert.deepEqual(fit, { shown: "简体中文", inside: true, cut: false, sideways: false }, `${width}px`);
        await pick.click();
        const items = page.locator(".proto-menu .pm-item");
        await items.first().waitFor();
        const menu = await items.evaluateAll((bs) => bs.map((b) => {
          const n = b.querySelector(".pm-name"), box = b.getBoundingClientRect();
          return { name: n.textContent, whole: n.scrollWidth <= n.clientWidth + 1 && box.left >= 0 && box.right <= innerWidth };
        }));
        assert.deepEqual(menu, ["跟随系统", "English", "简体中文"].map((name) => ({ name, whole: true })), `${width}px`);
        await page.close();
      }
    } finally { await browser.close(); }
  });
}
