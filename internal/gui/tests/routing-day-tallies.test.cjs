// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
// the gateway keeps ten requests, all on the quiet account; the day's
// history says the busy one answered 88 of 90 tries, and the quiet one 12
const quiet = { id: "prov/quiet", provider: "prov", name: "Prov", who: "Quiet@Example.com", kind: "account", agent: "prov", model: "m" };
const routes = Array.from({ length: 10 }, (_, i) => ({
  id: 100 + i, seq: 100 + i, time: iso(now - (60 - i) * 1000), agent: "prov", model: "m", provider: "prov", done: true, status: 200, ms: 300,
  order: [quiet], tries: [{ id: "prov/quiet", model: "m", start: iso(now - (60 - i) * 1000), done: true, ms: 250, status: 200 }],
}));
const tallies = {
  '["prov","busy@example.com"]': { id: "prov/busy", provider: "prov", name: "Prov", who: "busy@example.com", kind: "account", agent: "prov", model: "m", tried: 90, ok: 88, fails: { rate: 2 } },
  '["prov","quiet@example.com"]': { id: "prov/quiet", provider: "prov", name: "Prov", who: "quiet@example.com", kind: "account", agent: "prov", model: "m", tried: 12, ok: 12 },
};
const words = { en: "Accounts and keys", zh: "账号与密钥" };

function serve(lang) {
  const state = { agents: [{ id: "prov", name: "Prov", path: "/test/prov", fields: [] }], profiles: [], settings: { lang, theme: "light", quotaLeft: false } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: new Date().toISOString(), seq: 110, totals: { requests: 102, rerouted: 0, errors: 2 }, routes });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [{ day: new Date(now).toISOString().slice(0, 10), requests: 102 }], routes: [], tallies });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage/quotas/history") return json([]);
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the request list spans Routing even with account tallies`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of Object.keys(words)) {
      await t.test(lang, async () => {
        const ctx = await browser.newContext({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
        try {
          const page = await ctx.newPage();
          page.setDefaultTimeout(5000);
          page.setDefaultNavigationTimeout(60000);
          const errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang));
          await page.goto("http://magpie.test/?view=routing");
          const requests = page.locator("#view-routing .rt-reqs");
          await requests.locator(".rt-req").first().waitFor();
          const view = page.locator("#view-routing");
          assert.equal(await view.getByText(words[lang], { exact: true }).count(), 0);
          assert.equal(await view.locator("#rtReadAllowances, .rt-acts, .rt-acts-foot").count(), 0);
          assert.equal(await view.getByText("busy@example.com").count(), 0);
          assert(await requests.evaluate((e) => e.clientWidth >= e.closest(".rt-more").clientWidth * .95));
          assert.deepEqual(errors, []);
        } finally {
          await ctx.close();
        }
      });
    }
  });
}
