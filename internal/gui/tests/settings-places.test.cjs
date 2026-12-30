// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { recordNavigationErrors } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function server(lang, web) {
  const cur = {
    theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd", textSize: 100,
    version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false, trayUsage: "", trayUsageEvery: 3,
    visionModels: [], imageGenModels: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:${web},textSize:100};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light", textSize: 100 }, fx: cur.fx });
    if (url.pathname === "/api/settings") return json(cur);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/providers") return json({ providers: [] });
    if (url.pathname === "/api/usage/quotas") return json([{ provider: "codex", name: "Codex", icon: "openai", plan: "Plus", user: "dev.one@example.com", windows: [{ name: "5 hours", used: 20 }] }]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const fits = (page) => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}: Settings' rows sit with their feature`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const open = async (web, view) => {
          const page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
          page.setDefaultTimeout(6000);
          page.setDefaultNavigationTimeout(60000);
          page.errors = [];
          recordNavigationErrors(page, engine, page.errors);
          await page.route("**/*", server(lang, web));
          await page.goto("http://magpie.test/?view=" + view);
          return page;
        };
        const tr = (page, s) => page.evaluate((s) => t(s), s);

        let page = await open(false, "settings&tab=usage");
        await page.locator("#currencySegs .opt").first().waitFor();
        assert.equal(await page.locator("#alertHead, #alertList").count(), 0);
        assert(await page.locator("#trayCostRow").isVisible(), "the app has a menu bar");
        assert(await fits(page), "fits");
        assert.deepEqual(page.errors, []);

        // magpie web: no menu bar, so no empty Menu bar cost row
        page = await open(true, "settings&tab=usage");
        await page.locator("#currencySegs .opt").first().waitFor();
        assert.equal(await page.locator("#trayCostRow").isVisible(), false, "no Menu bar cost row in megapie web");
        assert(await fits(page), "fits in megapie web");
        assert.deepEqual(page.errors, []);

        // Models › Routing: the rows about where a request goes, after the
        // replies' own rows, and the busy model's place out of Network
        page = await open(false, "settings&tab=models");
        const rhead = page.locator("#routeList").locator("xpath=preceding-sibling::*[1]");
        await rhead.waitFor();
        assert.equal((await rhead.textContent()).trim(), await tr(page, "Routing"));
        for (const id of ["refusalRetriesRow", "retryAfterCapRow", "busyLoadRow"]) {
          assert.equal(await page.locator(`#routeList > #${id}`).count(), 1, id + " under Routing");
        }
        assert(await page.evaluate(() => document.querySelector("#replyList").compareDocumentPosition(document.querySelector("#routeList")) & Node.DOCUMENT_POSITION_FOLLOWING), "after the replies' rows");
        assert.equal(await page.locator("#busyLoadRow").count(), 1, "one busy model row, not one in Network too");
        assert(await page.locator("#busyLoadRow").isVisible(), "shown on the Models tab");
        assert(await fits(page), "fits");
        assert.deepEqual(page.errors, []);

        page = await open(false, "routing");
        await page.locator("#rtFold").waitFor();
        assert.equal(await page.locator("#rtToSet").count(), 0);
        assert(await fits(page), "the Routing page fits");
        assert.deepEqual(page.errors, []);

        page = await open(false, "usage");
        await page.locator("#quotaHead").waitFor();
        assert.equal(await page.locator("#usageToSet").count(), 0);
        assert(await fits(page), "the Usage page fits");
        assert.deepEqual(page.errors, []);
      });
    }
  }
}
