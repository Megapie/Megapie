// Run with Node's test runner and Playwright on the module path; see README.md.
// Verify the visible settings sections and the order of the routing controls.
// The app and gateway mode, every language, wide and narrow, Chromium and
// WebKit; the API is faked here and nothing reaches the network.
// `MAGPIE_ASSETS` selects older assets to see it fail, `BROWSER` and
// `LANGS` narrow a run.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const adv = { en: "Advanced", zh: "高级" };

function serve(lang, gateway, sessionsOff) {
  const settings = {
    lang, theme: "light", currency: "usd", fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    keepHeldAfter: 10,
    builtins: sessionsOff ? [{ id: "sessions", name: "Sessions", on: false }] : [],
    ...(gateway ? { web: true, gatewayOn: true } : {}),
  };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:${gateway}${gateway ? ",gateway:true" : ""}};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: settings.fx });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await r.fulfill({ body: await fs.readFile(file), contentType }); } catch { await r.fulfill({ status: 404, body: "" }); }
  };
}

// the page's Advanced folds that show, and whether the one is its last line
const folds = (page, tab) => page.evaluate((tab) => {
  const pg = document.getElementById("setPage-" + tab);
  const shown = [...pg.children].filter((n) => n.getClientRects().length);
  return [...pg.querySelectorAll(".adv-fold")].filter((d) => d.getClientRects().length).map((d) => ({
    id: d.id || d.className,
    label: d.querySelector(":scope > .adv-title").textContent.trim(),
    last: shown.at(-1) === d,
    rows: [...d.querySelectorAll(".row")].filter((r) => r.getClientRects().length).map((r) => r.id || r.className),
  }));
}, tab);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(adv))) {
    for (const gateway of [false, true]) {
      for (const width of [1100, 420]) {
        test(`${engine} ${lang} ${gateway ? "gateway" : "app"} ${width}px: settings sections and routing controls appear in order`, async (t) => {
          const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
          t.after(() => browser.close());
          const page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" })).newPage();
          page.setDefaultTimeout(8000);
          page.setDefaultNavigationTimeout(60000);
          const errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang, gateway, false));
          await watchSettingsReads(page);
          await page.goto("http://magpie.test/?view=settings&tab=models");
          await settingsDrawn(page);
          const want = ["keepHeldAfterRow", "retryCountRow", "retryCodesRow", "passCodesRow"];
          for (const id of want) await page.locator(`#setPage-models #${id}`).waitFor({ state: "attached" });

          // each tab the page offers (a wide window lists them in the
          // sidebar, so the tab buttons are clicked as card-gap does)
          const tabs = await page.evaluate(() => [...document.querySelectorAll("#setTabs [data-set]")].filter((b) => !b.hidden).map((b) => b.dataset.set));
          for (const tab of ["general", "usage", "models", "privacy"]) assert(tabs.includes(tab), `${tab} offered: ${tabs}`);
          const menuBar = { en: "Menu bar", zh: "菜单栏" };
          const sections = { general: adv[lang], models: adv[lang], privacy: adv[lang] };
          if (!gateway) sections.usage = menuBar[lang];
          await page.locator("#privacyMoreList > #skillCheckRow").waitFor({ state: "attached" });
          for (const tab of tabs) {
            await page.evaluate((x) => document.getElementById("setTab-" + x).click(), tab);
            await page.locator("#setPage-" + tab).waitFor();
            const f = await folds(page, tab);
            assert.deepEqual(f.map((x) => x.label), sections[tab] ? [sections[tab]] : [], `${tab}: ${JSON.stringify(f)}`);
            if (f.length) assert(f[0].last, `${tab} section comes last`);
          }
          assert.equal(await page.locator("#setPage-models #fallbackAllRow, #setPage-models #disabledModelsRow").count(), 0);
          const models = await page.evaluate(() => [...document.querySelectorAll("#modelsMoreList > .row")].map((r) => r.id));
          assert.deepEqual(models, want, "Models' Advanced in the page's order");
          assert(await page.evaluate(() => document.querySelector("#routeList").compareDocumentPosition(document.querySelector("#modelsMore")) & Node.DOCUMENT_POSITION_FOLLOWING), "Routing above Advanced");
          assert.deepEqual(await page.locator("#privacyMoreList > .row").evaluateAll((rows) => rows.map((r) => r.id)), ["skillCheckRow"]);
          assert(!(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)), "nothing wider than the window");
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.evaluate(() => document.getElementById("setTab-models").click());
            await page.locator("#setPage-models").screenshot({ path: path.join(process.env.ARTIFACT_DIR, `one-advanced-${engine}-${lang}-${gateway ? "gateway" : "app"}-${width}.png`) });
          }
          assert.deepEqual(errors, []);
        });
      }
    }
    test(`${engine} ${lang}: with Sessions off, Privacy keeps the skill check`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(8000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, false, true));
      await watchSettingsReads(page);
      await page.goto("http://magpie.test/?view=settings&tab=privacy");
      await settingsDrawn(page);
      await page.locator("#privacyMoreList > #skillCheckRow").waitFor({ state: "visible" });
      assert.deepEqual(await page.locator("#privacyMoreList > .row").evaluateAll((rows) => rows.map((r) => r.id)), ["skillCheckRow"]);
      const f = await folds(page, "privacy");
      assert.equal(f.length, 1, JSON.stringify(f));
      assert(f[0].last, "the page's last line");
      assert.equal(await page.locator("#gatewayKeepDaysRow, #gatewayKeepMBRow").count(), 0, "no recorded conversations' rows with Sessions off");
      assert.deepEqual(errors, []);
    });
  }
}
