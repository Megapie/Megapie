// Run with Node's test runner and Playwright on the module path; see README.md.
// Measure the gaps between cards, including cards beside fields or
// buttons, with Advanced both closed and open on every Library part.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { recordNavigationErrors } = require("./reader.cjs");
const { cardsTouching } = require("./card-cramp.cjs");
const { server, visitPages } = require("./app-pages.cjs");

const LANGS = process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"];
const WIDTHS = process.env.WIDTHS ? process.env.WIDTHS.split(",").map(Number) : [1180, 420];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": no two cards touch", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of LANGS) {
      for (const width of WIDTHS) {
        await t.test(`${lang} ${width}px`, async (st) => {
          const ctx = await browser.newContext({ viewport: { width, height: 2400 }, reducedMotion: "reduce" });
          st.after(() => ctx.close());
          const page = await ctx.newPage();
          page.setDefaultTimeout(10000);
          page.setDefaultNavigationTimeout(60000);
          const errors = [];
          recordNavigationErrors(page, engine, errors);
          await page.route("**/*", server(lang));
          const bad = [], seen = {}, folds = {};
          const check = async (where) => {
            await page.evaluate(() => document.fonts.ready);
            await page.waitForTimeout(50);
            const r = await page.evaluate(`(${cardsTouching.toString()})(document.body)`);
            seen[where] = r.count;
            for (const f of r.out) bad.push(`${where}: ${f}`);
            // again with every fold open, then as they were
            const shut = await page.evaluate(() => {
              const ds = [...document.querySelectorAll("details:not([open])")].filter((d) => d.getClientRects().length);
              for (const d of ds) { d.dataset.cardGapShut = ""; d.open = true; }
              return ds.length;
            });
            folds[where] = await page.locator(".adv-fold:visible").count();
            if (!shut) return;
            await page.waitForTimeout(50);
            const o = await page.evaluate(`(${cardsTouching.toString()})(document.body)`);
            for (const f of o.out) bad.push(`${where} (folds open): ${f}`);
            await page.evaluate(() => {
              for (const d of document.querySelectorAll("details[data-card-gap-shut]")) { d.open = false; delete d.dataset.cardGapShut; }
            });
          };

          await visitPages(page, (view) => check(view));

          // Settings, tab by tab
          await page.locator("#prefs").first().click();
          await page.locator("#view-settings .row").first().waitFor();
          const tabs = await page.evaluate(() => [...document.querySelectorAll("#setTabs [data-set]")].filter((b) => !b.hidden).map((b) => b.dataset.set));
          for (const id of tabs) {
            await page.evaluate((x) => document.getElementById("setTab-" + x).click(), id);
            await check("settings › " + id);
          }

          // the Library, tab by tab, each from a fresh load
          await page.locator('#nav button[data-view="library"]').first().click();
          await page.locator("#view-library .lib-tabs").first().waitFor({ state: "attached" });
          const libTabs = (await page.locator("#view-library .lib-tabs").first().getAttribute("data-kind")).split("|");
          for (const id of libTabs) {
            await page.evaluate((x) => localStorage.setItem("magpie.libTab", x), id);
            await page.goto("http://magpie.test/");
            await page.locator('#nav button[data-view="library"]').first().click();
            await page.waitForFunction(() => document.querySelector("#view-library .lib-body") && !document.querySelector("#view-library .lib-skel"))
              .catch((e) => { throw new Error(`library › ${id} never drew: ${e.message}`); });
            await check("library › " + id);
            // MCP and Skills draw one part at a time: every part is measured
            const bar = { mcp: ".lib-mcpparts", skills: ".lib-skillparts" }[id];
            if (!bar) continue;
            const parts = await page.locator(`#view-library ${bar} .opt`).evaluateAll((os) => os.map((o) => o.dataset.seg));
            assert.deepEqual(parts, ["router", id === "mcp" ? "servers" : "library", "found"]);
            for (const seg of parts) {
              await page.locator(`#view-library ${bar} .opt[data-seg="${seg}"]`).click();
              await page.waitForFunction(([bar, seg]) => document.querySelector(`#view-library ${bar} .opt[data-seg="${seg}"]`)?.getAttribute("aria-pressed") === "true" && !document.querySelector("#view-library .lib-skel"), [bar, seg]);
              await check(`library › ${id} › ${seg}`);
            }
          }

          if (process.env.CARDS_SEEN) console.log(lang, width, JSON.stringify(seen), "advanced sections:", JSON.stringify(folds));
          for (const where of ["library › mcp › router", "library › skills › router"]) {
            assert.ok(folds[where] >= 1, `${where}: its Advanced section was never shown`);
          }
          for (const where of ["library", "settings › usage", "library › mcp › router", "library › skills › router", "library › skills › library"]) {
            assert.ok(seen[where] >= 2, `${where}: only ${seen[where]} cards were found`);
          }
          for (const where of ["usage", "usage:open", "usage:requests", "settings › network"]) {
            assert.ok(seen[where] >= 4, `${where}: only ${seen[where]} cards were found`);
          }
          assert.deepEqual(bad, [], `${bad.length} pairs of cards touch`);
          assert.deepEqual(errors, []);
        });
      }
    }
  });
}
