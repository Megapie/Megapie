// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

function serve(lang, desktop) {
  const settings = { theme: "light", lang, tray: "panel", currency: "usd" };
  const relay = { id: "relay", name: "Relay", icon: "generic", host: "relay.test", chat: "https://relay.test/v1",
    responses: "", anthropic: "", models: [{ id: "fixture-model", name: "Fixture model", on: true }], agents: [], fallback: [], headers: {},
    key: { set: true, masked: "sk-…1234" }, keyList: [], ready: true };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,desktop:${desktop}};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [relay], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage") return json({ days: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/library") return json({ dir: "/home/u/.magpie/library", backups: "/home/u/.magpie/backups", home: "/home/u", agents: [],
      instructions: { agents: [], sets: [] }, foundServers: [], projects: [], foundSkills: [], skills: [], servers: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: browser tabs leave no room for window buttons`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(async () => { await browser.close(); });
      const open = async ({ platform = "Win32", desktop = false, width = 1100, view = "providers" } = {}) => {
        const context = await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" });
        await context.addInitScript((p) => Object.defineProperty(Navigator.prototype, "platform", { get: () => p }), platform);
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, desktop));
        await page.goto(`http://magpie.test/`);
        await page.waitForFunction(() => document.querySelector("header.top"));
        await page.waitForSelector("#nav button.on");
        if (view !== "agents") {
          await page.evaluate((v) => show(v), view);
          await page.waitForSelector(`#view-${view}:not([hidden])`);
        }
        await page.waitForTimeout(300);
        return { page, errors, context };
      };

      for (const o of ["Win32", "MacIntel", "Linux x86_64"].flatMap(platform => [false, true].map(desktop => ({ platform, desktop })))) {
        const { page, errors, context } = await open(o);
        assert.equal(await page.locator("#wincap, #winclose, .modal-grip").count(), 0, `${JSON.stringify(o)}: no caption buttons`);
        assert.notEqual(await page.evaluate(() => getComputedStyle(document.querySelector("header.top")).paddingRight), "146px", `${JSON.stringify(o)}: no room kept for them`);
        assert.deepEqual(errors, []);
        await context.close();
      }
    });
  }
}
