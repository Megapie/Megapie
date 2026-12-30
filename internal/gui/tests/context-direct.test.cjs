const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

function serve(lang, data) {
  const state = {
    agents: [{ id: "claude", name: "Claude Code", path: "/test/claude", fields: [] }],
    clients: [{ id: "claude", name: "Claude Code", icon: "claude-color" }],
    profiles: [], settings: { lang, theme: "light" },
  };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/context") return json(data);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 0, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file).catch(() => ""), contentType, status: 200 });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": local Context shows usage without gateway prompts or transcript links", async (t) => {
    const browser = await ({ chromium, webkit })[engine].launch();
    t.after(() => browser.close());
    for (const [lang, width] of [["zh", 375], ["en", 1280]]) {
      const page = await browser.newPage({ viewport: { width, height: 800 } });
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      await page.addInitScript(() => localStorage.setItem("magpie.usageTab", "context"));
      await page.route("**/*", serve(lang, {
        days: 7, sessions: [], agents: [],
        direct: [
          { agent: "claude", calls: 2, input: 100, output: 20, cacheWrite: 50, cacheRead: 150, cacheUnknown: 0 },
          { agent: "pi", calls: 1, input: 90, output: 4, cacheRead: 0, cacheWrite: 0, cacheUnknown: 90, analysis: { median: 90, growth: 12, peakFill: 0.25 } },
        ],
      }));
      await page.goto("http://magpie.test/?view=usage");
      const cards = page.locator("#contextPane .ctx-agent");
      await cards.nth(1).waitFor();
      assert.match(await cards.first().innerText(), /Claude Code/);
      assert.deepEqual(await cards.first().locator(".ctx-fact b").allTextContents(), ["300", "20", "50.00%"]);
      assert.deepEqual(await cards.last().locator(".ctx-fact b").allTextContents(), ["90", "4", "—", "90", "+12", "25%"]);
      assert.equal(await page.locator("#contextPane .ctx-grade, #contextPane .ctx-mix, #contextPane button, #contextPane .ctx-none").count(), 0);
      assert.ok(await cards.first().evaluate((el) => el.scrollWidth <= el.clientWidth));
      await page.close();
    }
  });
}
