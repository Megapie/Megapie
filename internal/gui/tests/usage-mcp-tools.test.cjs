// Requests links to the one tool breakdown in Library.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const assets = process.env.ASSET_DIR || path.resolve(__dirname, "../assets");
const now = new Date();
const rows = [["github", "create_issue", ""], ["fetch", "fetch", ""], ["github", "create_issue", "boom"]].map(([server, tool, error], i) => ({
  route_id: 20 - i, t: new Date(now - i * 60000).toISOString(), kind: "mcp", agent: "claude", agentName: "Claude Code", icon: "claude-color",
  provider: server, providerName: server, model: tool, req: tool, served: tool, in: 0, out: 0, ms: 120, status: error ? 500 : 200, error, cost: 0, priced: true }));
function ledger() {
  return { rows, offset: 0, total: rows.length, calls: rows.length, errors: 1, input: 0, output: 0, cache_read: 0, cache_write: 0, cost: 0, unpriced: 0,
    agents: [{ id: "claude", name: "Claude Code", icon: "claude-color" }], purposes: ["kind:mcp", "unmarked"] };
}
function server(lang, asked) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs={lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], models: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/usage/requests") { asked.push(url.searchParams); return json(ledger(url.searchParams)); }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}
for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: MCP calls have one breakdown in Library`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 1100, height: 800 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(7000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], asked = [];
      page.on("pageerror", (e) => { if (!/^ResizeObserver loop completed with undelivered notifications/.test(e.message)) errors.push(e.message); });
      await page.route("**/*", server(lang, asked));
      // no purpose picked: no count of tools
      await page.goto("http://magpie.test/?view=usage&tab=requests");
      await page.waitForFunction(() => document.querySelectorAll("#ledWrap tbody tr.led-row").length === 3);
      assert.equal(await page.locator("#ledTools").isHidden(), true);

      await page.goto("http://magpie.test/?view=usage&tab=requests&purpose=kind:mcp");
      await page.locator("#ledTools").waitFor();
      assert.equal(asked.at(-1).get("purpose"), "kind:mcp");
      assert.equal(await page.locator(".led-tools").count(), 0);
      assert.equal(await page.locator("#ledWrap tbody tr.led-row").count(), 3);
      assert.deepEqual(errors, []);
    });
  }
}
