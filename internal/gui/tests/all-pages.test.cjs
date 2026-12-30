const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = process.env.MAGPIE_ASSETS ? path.resolve(process.env.MAGPIE_ASSETS) : path.resolve(__dirname, "../assets");

function server(lang, hidden) {
  const settings = { lang, theme: "light", builtins: [], useForHidden: hidden };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (d) => route.fulfill({ json: d });
    if (url.pathname === "/boot.js") {
      const boot = settings;
      return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify(boot)};` });
    }
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [], pools: [], templates: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/plugin-panels") return json([]);
    if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/_magpie/")) return json({});
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": all enabled pages stay visible without a feature picker", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const pages = ["groups", "gateway", "usage"];
    const page = await browser.newPage({ viewport: { width: 1280, height: 860 } });
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    await page.route("**/*", server("zh", pages));
    await page.goto("http://magpie.test/?view=settings");
    await page.locator("#langPick").waitFor();
    assert.equal(await page.locator("#sync").isVisible(), false);
    for (const id of pages) assert.ok(await page.locator(`#nav button[data-view="${id}"]`).isVisible(), id);
    assert.equal(await page.getByText("显示哪些功能", {exact:true}).count(), 0);
  });
}
