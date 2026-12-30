const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.resolve(__dirname, "../assets"));

function serve(lang, asked) {
  const settings = { theme: "light", lang, quotaLeft: false, currency: "usd" };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage") {
      const p = url.searchParams.get("period");
      asked.push(p);
      return json({ period: p, calls: 0, errors: 0, input: 0, output: 0, reasoning: 0, unpriced: 0, cost: 0, bucket: "day", series: [], agents: [], models: [], path: "" });
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const months = { en: "This month", zh: "本月" };
const LANGS = process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(months);
const WIDTHS = process.env.WIDTHS ? process.env.WIDTHS.split(",").map(Number) : [1100, 390];
const nov30 = new Date(2026, 10, 30, 23, 50);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of LANGS) {
    for (const width of WIDTHS) {
      test(`${engine} ${lang} ${width}px: Custom ranges stay in the menu`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        let page;
        t.after(async () => {
          if (process.env.ARTIFACT_DIR && page) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-usage-range-pins.png`) });
          }
          await browser.close();
        });
        // the page's days in the zone this test's dates are made in (WebKit
        // doesn't take TZ from the environment)
        page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce", timezoneId: Intl.DateTimeFormat().resolvedOptions().timeZone })).newPage();
        page.setDefaultTimeout(8000);
        page.setDefaultNavigationTimeout(60000);
        await page.clock.install({ time: nov30 });
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const asked = [];
        await page.route("**/*", serve(lang, asked));
        await page.addInitScript(() => localStorage.setItem("magpie.usagePins", '["month"]'));
        await page.goto("http://magpie.test/?view=usage");
        const phone = width < 600;
        const headMenu = page.locator("#usageRangeMenu");
        const ready = () => page.waitForFunction(() => document.querySelector("#period .opt") && !document.querySelector("#view-usage.loading"));
        await ready();
        assert.equal(await page.locator("#period").isVisible(), !phone);
        // the strip's names, as the page shows them: the strip, or a phone's menu of it
        const names = () => page.$$eval("#period > .opt", (os) => os.map((o) => o.textContent.trim()));
        const openDays = async () => {
          if (phone) {
            await headMenu.click();
            const items = page.locator(".proto-menu .pm-item");
            await items.first().waitFor();
            await items.last().click();
          } else await page.locator("#period .range-opt").click();
          await page.locator(".range-menu").waitFor();
        };
        assert.equal((await names()).length, 6);
        if (!phone) {
          await page.locator("#period .opt").first().click({ button: "right" });
          assert.equal(await page.locator(".proto-menu").count(), 0);
        }
        await openDays();
        assert.equal(await page.locator(".range-menu .rm-pin").count(), 0);
        await page.locator(".range-menu .rm-span").filter({ hasText: months[lang] }).first().click();
        await page.waitForFunction(() => document.querySelector("#period .range-opt.on"));
        assert(asked.includes("2026-11-01..2026-11-30"), JSON.stringify(asked));
        assert.deepEqual(errors, []);
      });
    }
  }
}
