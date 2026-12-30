// Verify that a privacy preference can be saved without sending removed analytics options.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function serve(lang, settings, saved) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings/archive") {
      const b = req.postDataJSON();
      saved.push(b);
      return json(Object.assign(settings.archive, b));
    }
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") { const b = req.postDataJSON(); saved.push(b); Object.assign(settings, b); }
      return json(settings);
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const words = {
  en: { count: "Count me as a user", share: "Share the agents, providers, models and plugins I use", personal: "Mask personal data", on: "On", off: "Off" },
  zh: { count: "计入用户数", share: "分享我使用的 Agent、供应商、模型和插件", personal: "脱敏个人信息", on: "开启", off: "关闭" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    const w = words[lang];
    test(`${engine} ${lang}: Privacy saves request visibility without analytics settings`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const errors = [];
      const settings = { theme: "light", lang, archive: {on:true,folder:"~/archive",cap:1<<30}, tray: "panel", currency: "usd" }, saved = [];
      const context = await browser.newContext({ viewport: { width: 900, height: 760 }, reducedMotion: "reduce" });
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, settings, saved));
      await watchSettingsReads(page);
      await page.goto("http://magpie.test/?view=settings&tab=privacy");
      await settingsDrawn(page); // rows found are the ones that stay (#1659)
      const panel = page.locator("#setPage-privacy");
      const names = await panel.locator(".row .name").allTextContents();
      for (const removed of [w.count, w.share, w.personal]) assert.ok(!names.includes(removed), removed);
      const direct = panel.locator("#directContext [role=switch]");
      assert.equal(await direct.getAttribute("aria-checked"), "false");
      await direct.click();
      await panel.locator('#directContext [aria-checked="true"]').waitFor();
      assert.equal(saved.at(-1).directContext, true);
      assert.equal(settings.archive.on, true);
      await panel.locator("#requestArchive [role=switch]").click();
      await panel.locator('#requestArchive [aria-checked="false"]').waitFor();
      assert.deepEqual(saved.at(-1), { on: false });
      for (const field of ["noStats", "noUsageStats"]) assert.ok(!Object.hasOwn(saved.at(-1), field));
      assert.equal(settings.directContext, true);
      await direct.click();
      await panel.locator('#directContext [aria-checked="false"]').waitFor();
      assert.equal(saved.at(-1).directContext, false);
      await context.close();
      assert.deepEqual(errors, []);
    });
  }
}
