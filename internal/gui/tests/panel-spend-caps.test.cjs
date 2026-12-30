// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

const subs = [{ provider: "codex", name: "Codex", icon: "codex-color", user: "x@y.z", plan: "Plus", windows: [{ name: "5-hour", used: 8 }] }];
const inHours = (h) => new Date(Date.now() + h * 3600e3).toISOString();
const caps = () => [
  { id: "spend:ds|budget|day", provider: "ds", name: "DeepSeek", icon: "deepseek-color", usd: 5, period: "day", spent: 2, reset: inHours(5) },
  { id: "spend:ds|budget|week", provider: "ds", name: "DeepSeek", icon: "deepseek-color", usd: 5, period: "week", spent: 6, reset: inHours(50), held: true },
  { id: "spend:ds|key|k1", provider: "ds", name: "DeepSeek", icon: "deepseek-color", key: "main", usd: 10, cny: 70, rate: 7, period: "month", spent: 2, reset: inHours(300) },
];

function server(lang, { quotas, posts = [] }) {
  let cur = {
    theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd",
    trayUsage: "", trayUsages: [], trayUsageEvery: 3, version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", visionModels: [], imageGenModels: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: cur });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const body = req.postDataJSON();
        posts.push(body);
        cur = { ...cur, ...body };
      }
      return json(cur);
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") return json(quotas);
    if (url.pathname === "/api/usage/quotas/history") return json([]);
    if (url.pathname === "/api/usage/spendcaps") return json(caps());
    if (url.pathname === "/api/usage") return json({ days: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: Settings lists the spend caps and budgets for the menu bar`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", server(lang, { quotas: subs, posts }));
      await page.goto("http://magpie.test/?view=usage");
      await page.locator("#prefs").click();
      await openPart(page, "usage");
      const pill = page.locator("#trayUsagePick button");
      await pill.waitFor();
      await pill.scrollIntoViewIfNeeded();
      await pill.click();
      const items = page.locator(".proto-menu .pm-item");
      await items.first().waitFor();
      const rows = await items.evaluateAll((bs) => bs.map((b) => [b.querySelector(".pm-name").textContent.trim(), b.querySelector(".pm-note").textContent.trim()]));
      const w = await page.evaluate(() => ({ budget: t("Budget"), cap: t("Spend cap") }));
      // after the subscription, before magpie's two totals
      assert.equal(rows.length, 1 + 1 + 3 + 2, JSON.stringify(rows));
      assert.equal(rows[1][0], "Codex");
      assert.deepEqual(rows.slice(2, 5).map((r) => [r[0], r[1].split(" · ")[0]]), [["DeepSeek", w.budget], ["DeepSeek", w.budget], ["DeepSeek · main", w.cap]]);
      assert.ok(rows[4][1].includes("¥14.00") && rows[4][1].includes("¥70.00"), rows[4][1]);
      await items.nth(2).click();
      await page.keyboard.press("Escape");
      await page.waitForFunction(() => document.querySelector("#trayUsagePick button").textContent.trim() === "DeepSeek");
      assert.deepEqual(posts.at(-1).trayUsages, ["spend:ds|budget|day"]);
      assert.deepEqual(errors, []);
    });
  }
}
