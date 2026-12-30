// Run with Node's test runner and Playwright on the module path; see README.md.
// The "Provider in model names" setting (#335: 希望 Codex 模型列表里的显示名可以
// 不带 · routing group / · 提供商 后缀): on by default; Off posts
// settings/plain-names on its own (so the agents' lists are written again)
// with mode off and lights Off, On posts it back, and neither click scrolls
// the Settings page. English and Chinese, Chromium and WebKit; no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function settingsPayload(over) {
  return {
    theme: "light", lang: "en", tray: "panel", quotaLeft: false, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    codexWarmup: "", claudeWarmup: "", codexWarmAt: "", claudeWarmAt: "", noStats: false,
    trayUsage: "", trayUsageEvery: 3, vision: "", imageGen: "",
    version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    ...over,
  };
}

function server(lang, posted) {
  let cur = settingsPayload({ lang });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings/plain-names") {
      const body = req.postDataJSON();
      posted.push(["plain-names", body]);
      cur = { ...cur, plainNames: body.mode === "off", idNames: body.mode === "id" };
      return json(cur);
    }
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const body = req.postDataJSON();
        posted.push(["settings", body]);
        cur = { ...cur, ...body };
      }
      return json(cur);
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const want = {
  en: { name: "Model name format", off: "Model name only", id: "Model id", on: "Name with provider" },
  zh: { name: "模型名称格式", off: "只显示模型名", id: "模型 ID", on: "模型名 · 供应商" },
};
const view = (page) => page.locator("#view-settings").evaluate((v) => v.scrollTop);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: the agents' lists name models with their providers, or not`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const context = await browser.newContext({ viewport: { width: 900, height: 480 }, reducedMotion: "reduce" });
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posted = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", server(lang, posted));
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-plain-names.png`) });
        }
        await browser.close();
      });
      await watchSettingsReads(page);
      await page.goto("http://magpie.test/?view=settings");
      await settingsDrawn(page); // rows found are the ones that stay (#1659)
      const pick = page.locator("#plainNamesSegs .model-format");
      await pick.waitFor();
      assert.equal(await page.locator("#idNamesRow, #firstNamesRow").count(), 0);
      const row = page.locator(".row.pref", { has: page.locator("#plainNamesSegs") });
      assert.equal((await row.locator(".name").textContent()).trim(), want[lang].name);
      assert.equal(await row.locator(".sub").count(), 0, "the name says enough (1ooogle on X)");
      assert.equal((await pick.textContent()).trim(), want[lang].on);
      const select = async (mode) => {
        await pick.click();
        const menu = page.locator(".proto-menu");
        assert.deepEqual(await menu.locator(".pm-name").allTextContents(), ["off", "on", "id"].map((k) => want[lang][k]));
        assert.deepEqual(await menu.locator(".pm-note").allTextContents(), ["GPT-5.5", "GPT-5.5 · ChatGPT", "codex/gpt-5.5"]);
        if (process.env.ARTIFACT_DIR && mode === "off") {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await menu.screenshot({animations: "disabled", path: path.join(process.env.ARTIFACT_DIR, lang + "-format.png")});
        }
        await menu.locator(".pm-item").filter({hasText: want[lang][mode]}).click();
        await pick.filter({hasText: want[lang][mode]}).waitFor();
      };

      // scrolled by a wheel till the row is mid-view (a real wheel, so the
      // reader's-scroll guard lets it stick), Off moves nothing and is
      // posted on its own
      const box = await page.locator("#view-settings").boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      const top = () => page.locator("#plainNamesSegs").evaluate((e) => e.getBoundingClientRect().top);
      for (let i = 0; i < 40 && (await top()) > 240; i++) { await page.mouse.wheel(0, 100); await page.waitForTimeout(30); }
      const before = await view(page);
      assert(before > 0, "the settings list must scroll to the row");
      await select("off");
      await page.waitForTimeout(400);
      assert.equal(await view(page), before, "the click scrolled the page");
      assert.deepEqual(posted, [["plain-names", { mode: "off" }]]);

      await select("id");
      assert.deepEqual(posted.at(-1), ["plain-names", { mode: "id" }]);
      await select("on");
      assert.deepEqual(posted.at(-1), ["plain-names", { mode: "on" }]);
      assert.equal(await view(page), before, "the click scrolled the page");
      assert.deepEqual(errors, []);
    });
  }
}
