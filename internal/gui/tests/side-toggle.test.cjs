// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));

function serve(lang) {
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { url: "http://127.0.0.1:3425", running: true, window: true } });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: desktop navigation stays vertical`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["zh", "en"]) {
      const page = await browser.newPage({ viewport: { width: 1334, height: 800 } });
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      await page.route("**/*", serve(lang));
      await page.addInitScript(() => localStorage.setItem("magpie.navLayout", "top"));
      await page.goto("http://magpie.test/");
      await page.locator("#nav > button[data-view=providers]").click();
      await page.locator("#view-providers").waitFor();
      assert.ok(await page.locator("#side #nav").isVisible());
      assert.equal(await page.locator("#sideToggle").count(), 0);
      await page.keyboard.press("Control+Shift+s");
      await page.keyboard.press("Control+Meta+s");
      await page.setViewportSize({ width: 800, height: 760 });
      await page.locator("#side #nav > button[data-view=agents]").click();
      await page.locator("#view-agents").waitFor();
      const agents = await page.locator("#nav > button[data-view=agents]").boundingBox();
      const providers = await page.locator("#nav > button[data-view=providers]").boundingBox();
      assert.ok(providers.y >= agents.y + agents.height && providers.x === agents.x);
      await page.close();
    }
  });
}
