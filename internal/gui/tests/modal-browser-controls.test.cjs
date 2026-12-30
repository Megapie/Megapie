// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const assets = path.resolve(__dirname, "../assets");

function fixture(lang) {
  const settings = { theme: "light", lang, tray: "panel", currency: "usd", textSize: 100, version: "0.1.700", redactWords: [], lanURLs: [], otel: {} };
  const relay = { id: "relay", name: "A relay whose name runs on well past the width of its own field", icon: "generic", host: "relay.test", chat: "https://relay.test/v1",
    responses: "", anthropic: "", models: [{ id: "fixture-model", name: "Fixture model", on: true }], agents: [], fallback: [], headers: {},
    key: { set: true, masked: "sk-…1234" }, keyList: [], ready: true };
  const providers = { providers: [relay], presets: [], excluded: [], gateway: { running: true, window: true } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme: "light", textSize: 100, web: true })};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    try { await route.fulfill({ body: await fs.readFile(file), contentType: { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)] }); }
    catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"]) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 440]) {
      test(`${engine} ${lang} ${width}px: the browser dialog makes the header inert and closes on a backdrop click`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await browser.newPage({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(lang));
        await page.goto("http://magpie.test/?view=providers");
        const modal = page.locator("#modal");
        const kinds = [
          ["the provider editor", async () => { await page.locator('#providers .row.provider[data-id="relay"]').click(); }],
          ["a new provider's editor, from the add sheet", async () => { await page.locator("#addProvider").click(); await page.locator("#addSheet .row-head .custom").click(); }],
        ];
        for (const [name, open] of kinds) {
          await open();
          await page.getByRole("dialog").first().waitFor();
          await modal.waitFor({ state: "visible" });
          await page.waitForTimeout(400);
          assert.equal(await modal.locator(".modal-grip").count(), 0);
          assert.ok(await page.locator("header.top").evaluate((e) => e.inert), "the header is inert");
          const buttons = modal.locator(".dialog button:visible, .dialog input:visible");
          const n = Math.min(await buttons.count(), 6);
          assert.ok(n > 0, `${name}: the dialog has controls`);
          await page.mouse.click(width - 4, 4);
          await modal.waitFor({ state: "hidden" });
        }
        assert.deepEqual(errors, []);
      });
    }
  }
}
