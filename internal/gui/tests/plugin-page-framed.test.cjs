// Run with Node's test runner and Playwright on the module path; see README.md.
// MAGPIE_ASSETS selects older assets to see it fail.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.resolve(__dirname, "../assets"));
const bridge = path.resolve(__dirname, "../pagebridge.js");

const FINE = "b".repeat(32), WEB = "c".repeat(32);
const entry = (tok, name, title) => ({ spec: "/x/" + name, name, key: "plugin-" + name, title, reads: [], url: `/_magpie/plugin/${tok}/index.html` });
const pages = [
  entry(FINE, "fine", "Fine"),
  // as /api/plugin-pages lists a page with a service to a browser
  { ...entry(WEB, "web", "Web"), service: "_magpie/service/" },
];
const PAGE = `<!doctype html><meta charset="utf-8"><script src="_magpie/bridge.js"></script><script src="app.js"></script><p id="ok">drawn</p>`;

function server(lang) {
  return async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/plugin-pages") return json(pages);
    if (url.pathname === "/api/plugin-pages/options") return json({});
    if (url.pathname.startsWith("/api/")) return json({});
    const m = url.pathname.match(/^\/_magpie\/plugin\/([0-9a-f]{32})\/(.+)$/);
    if (m) {
      const rel = m[2];
      const headers = { "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-cache" };
      let body = null, type = "text/html";
      if (rel === "_magpie/bridge.js") { body = await fs.readFile(bridge); type = "text/javascript"; }
      else if (rel === "index.html") body = PAGE;
      else if (rel === "app.js") { body = "1"; type = "text/javascript"; }
      if (body == null) return route.fulfill({ status: 404, body: "" });
      return route.fulfill({ status: 200, headers: { ...headers, "Content-Type": type }, body });
    }
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const frameOf = (page, tok) => page.frames().find((f) => f.url().includes(tok));
async function frameReady(page, tok) {
  await page.waitForFunction((tok) => [...document.querySelectorAll("iframe.plugin-frame")].some((f) => f.src.includes(tok)), tok);
  for (let i = 0; i < 100 && !frameOf(page, tok); i++) await page.waitForTimeout(50);
  return frameOf(page, tok);
}


for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: browser plugin pages render with or without a service proxy`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"])) {
      for (const width of [1100, 420]) {
        const where = `${engine} ${lang} ${width}`;
        const context = await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(8000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const posts = [];
        page.on("request", (r) => { if (r.method() === "POST" && r.url().includes("/api/plugin-pages/")) posts.push(new URL(r.url()).pathname); });
        await page.route("**/*", server(lang));
        await page.goto("http://magpie.test/");
        await page.locator("#nav button[data-plugin-page]").first().waitFor({ state: "attached" });

        // a page the server says nothing about is drawn as before
        await page.evaluate(() => show("plugin-fine"));
        const fine = await frameReady(page, FINE);
        await fine.locator("#ok").waitFor();
        await page.waitForTimeout(200);
        assert.equal(await page.locator("#view-plugin-fine .slot-error").count(), 0, `${where}: fine stays drawn`);

        // a browser's page reaches its service through the server: not asked
        await page.evaluate(() => show("plugin-web"));
        const web = await frameReady(page, WEB);
        await web.locator("#ok").waitFor();
        assert.equal(await page.locator("#view-plugin-web .slot-error").count(), 0, where);
        assert.deepEqual(posts, [], where);
        assert.deepEqual(errors, [], where);
        await context.close();
      }
    }
  });
}
