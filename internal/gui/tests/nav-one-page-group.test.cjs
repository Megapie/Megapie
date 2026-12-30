// Run with Node's test runner and Playwright on the module path; see README.md.
// A group of the sidebar has a name for two pages or more (the owner,
// 12-28: "My data 下面就一个 Library 收齐后没多少意义"). One down to a page
// has none, and its page is listed with those of no group. Usage always is,
// and Load after it, so a page is in one place on the Mac, in a browser and
// on a server with Load on (the owner, 12-28: webui 和 mac 不一样). A fold
// kept from when a group had a name leaves its pages in sight, as nothing
// would bring them back. The header names a page's group where the sidebar
// does. The phone's bar keeps the pages' own order. `MAGPIE_ASSETS` points
// at older assets to see it fail; `BROWSER` and `LANGS` narrow a run.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const words = {
  en: { models: "Models", extend: "Extend", usage: "Usage", providers: "Providers" },
  zh: { models: "模型", extend: "扩展", usage: "用量", providers: "供应商" },
};
const langs = process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(words);

function serve(boot) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ theme: "light", ...boot })};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang: boot.lang, theme: "light" }, gatewayMode: !!boot.gateway });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (["/api/usage/quotas", "/api/plugin-pages", "/api/plugin-panels"].includes(url.pathname)) return json([]);
    if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/_magpie/")) return json({});
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

// what the sidebar shows, top to bottom as it is seen: "#name" a group, else a page
const seen = (page) => page.evaluate(() => [...document.querySelectorAll("#nav > .nav-gl, #nav > button[data-view]")]
  .filter((e) => e.offsetParent && e.getBoundingClientRect().height > 0)
  .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)
  .map((e) => (e.matches(".nav-gl") ? "#" + e.textContent.trim() : e.dataset.view)));
const crumb = (page) => page.evaluate(() => [...document.querySelector("#crumb").children].filter((e) => e.tagName !== "I").map((e) => e.textContent));

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a sidebar group of one page has no name`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const open = async (st, boot, size = { width: 1200, height: 860 }) => {
      const context = await browser.newContext({ viewport: size, reducedMotion: "reduce" });
      st.after(() => context.close());
      const page = await context.newPage();
      page.setDefaultTimeout(6000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(boot));
      await page.goto("http://magpie.test/");
      await page.locator("#nav button.on").waitFor({ state: "attached" });
      return { page, errors };
    };

    for (const lang of langs) await t.test(lang, async (st) => {
      const w = words[lang];
      const models = ["#" + w.models, "providers", "routing", "groups", "gateway"], extend = ["#" + w.extend, "plugins", "discover"];
      const { page, errors } = await open(st, { lang, web: false, featuresOff: [], navFolded: ["insights"] });
      const alone = ["agents", "library", "usage", ...models, ...extend];
      assert.deepEqual(await seen(page), alone);

      await page.locator('#nav button[data-view="usage"]').click();
      await page.locator("#usageTab .opt").first().waitFor({ state: "attached" });
      await page.waitForFunction(() => document.querySelector("#side .nav-sub .nav-s"));
      assert.equal((await crumb(page))[0], w.usage, "no group in the header either");
      await page.locator('#nav button[data-view="providers"]').click();
      await page.waitForFunction(() => !document.querySelector("#view-providers").hidden);
      assert.deepEqual(await crumb(page), [w.models, w.providers]);

      assert.deepEqual(errors, []);
    });

    await t.test("a group down to one page loses its name, and has it back", async (st) => {
      const { page, errors } = await open(st, { lang: "en", web: false, featuresOff: ["groups", "gateway"], navFolded: ["models"] });
      assert.deepEqual(await seen(page), ["agents", "library", "usage", "#Models", "#Extend", "plugins", "discover"], "folded, two pages under it");
      await page.evaluate(() => { document.querySelector('#nav button[data-view="routing"]').hidden = true; navSubsAt = ""; navSubs(); });
      assert.deepEqual(await seen(page), ["agents", "library", "usage", "providers", "#Extend", "plugins", "discover"], "one left: in sight, after Usage");
      await page.evaluate(() => { document.querySelector('#nav button[data-view="routing"]').hidden = false; navSubsAt = ""; navSubs(); });
      assert.deepEqual(await seen(page), ["agents", "library", "usage", "#Models", "#Extend", "plugins", "discover"], "back under it");
      assert.deepEqual(errors, []);
    });

    await t.test("a server's gateway mode has the pages in the Mac's order, without Agents", async (st) => {
      const mac = await open(st, { lang: "en", web: false }), web = await open(st, { lang: "en", web: true, gateway: true });
      const both = await seen(mac.page);
      assert.deepEqual(both.slice(0, 3), ["agents", "library", "usage"]);
      assert.deepEqual(await seen(web.page), both.filter((v) => v !== "agents"));
      assert.deepEqual([...mac.errors, ...web.errors], []);
    });

    await t.test("a phone's bar keeps the pages' own order", async (st) => {
      const { page, errors } = await open(st, { lang: "en", web: true, featuresOff: [] }, { width: 390, height: 844 });
      await page.locator("#nav .nav-more").waitFor();
      const bar = await page.evaluate(() => [...document.querySelectorAll("#nav > button[data-view]")].filter((b) => b.offsetParent).map((b) => b.dataset.view));
      assert.deepEqual(bar, ["agents", "library", "providers", "routing"]);
      // the rest under More: Usage set off from the models by a line, not under their name
      await page.locator("#nav .nav-more").click();
      const rows = await page.$$eval(".nav-more-menu :is(.nm-head, .nm-gap, .pm-item:not(.nm-sub))", (es) => es.map((e) => (e.matches(".nm-gap") ? "-" : e.matches(".nm-head") ? "#" + e.textContent.trim() : e.dataset.v)));
      assert.deepEqual(rows, ["agents", "library", "#Models", "providers", "routing", "groups", "gateway", "-", "usage", "#Extend", "plugins", "discover", "-", "settings"]);
      assert.deepEqual(errors, []);
    });
  });
}
