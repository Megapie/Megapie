// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const quotas = (empty) => empty ? [] : [
  { provider: "claude", name: "Claude Code", icon: "claude-color", user: "a@b.c", windows: [{ name: "Weekly", used: 17.6 }, { name: "5-hour", used: 42.2 }] },
  { provider: "codex", name: "Codex", icon: "codex-color", user: "x@y.z", windows: [{ name: "5-hour", used: 8 }, { name: "Weekly", used: 100 }] },
  ...Array.from({ length: 6 }, (_, i) => ({ provider: "codex", name: "Codex", icon: "codex-color", user: `other-${i}@例子.test`, windows: [{ name: "Weekly", used: 25 }] })),
  { provider: "deepseek", name: "DeepSeek", icon: "deepseek-color", windows: [], balance: "¥12.30" },
  { provider: "kimi", name: "Kimi", icon: "kimi-color", windows: [{ name: "Weekly", used: 30 }] },
];

function serve(lang, empty, ready) {
  const settings = { theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd" };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") { await ready; return json(quotas(empty)); }
    if (url.pathname === "/api/usage") return json({ days: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: a menu-bar link opens Usage at the requested account`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(async () => { await browser.close(); });
      const errors = [];
      const open = async (url, viewport, init, empty, ready) => {
        // no reduced-motion emulation here: it makes every animation a
        // frame long, and the flash the cards light up with is one
        const context = await browser.newContext({ viewport });
        // what a click lands on is said by its scrolling there
        await context.addInitScript(() => {
          window.__scrolled = [];
          const scroll = Element.prototype.scrollIntoView;
          Element.prototype.scrollIntoView = function (options) { window.__scrolled.push(this.dataset.card || this.dataset.provider || this.tagName); scroll.call(this, options); };
        });
        for (const script of init || []) await context.addInitScript(script);
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, empty, ready));
        await page.goto(url);
        return page;
      };

      const visible = async (page, selector) => {
        await page.waitForFunction((selector) => {
          const e = document.querySelector(selector);
          if (!e) return false;
          const r = e.getBoundingClientRect(), v = e.closest(".view").getBoundingClientRect();
          return r.top >= v.top - 1 && r.bottom <= v.bottom + 1;
        }, selector).catch(async (err) => {
          const info = await page.locator(selector).evaluate((e) => {
            const v = e.closest(".view");
            return { target: e.getBoundingClientRect().toJSON(), view: v.getBoundingClientRect().toJSON(), scroll: v.scrollTop, max: v.scrollHeight - v.clientHeight, viewport: innerHeight };
          });
          throw new Error(err.message + " " + JSON.stringify(info));
        });
      };

      // the window: opened on its allowances (view=usage&tab=usage), the
      // Overview is the pane whatever the page was last left on, at the
      // provider's card
      const win = await open("http://magpie.test/?view=usage&tab=usage&provider=kimi", { width: 900, height: 700 }, [
        () => { try { localStorage.setItem("magpie.usageTab", "requests"); } catch {} },
      ]);
      await win.waitForFunction(() => !document.querySelector("#usagePane").hidden);
      assert.equal(await win.evaluate(() => document.querySelector("#ledgerPane").hidden), true, "the Requests the page was left on are not the pane");
      await win.waitForFunction(() => document.querySelector('.subscription-card[data-provider="kimi"]')?.classList.contains("flash"));
      assert.deepEqual(await win.evaluate(() => window.__scrolled.slice(-1)), ["kimi"], "the provider's card is scrolled to");
      await win.evaluate(async () => {
        document.querySelector('.subscription-card[data-provider="kimi"]').getAnimations().find((a) => a.animationName === "flash").currentTime = 600;
        await loadQuotas();
      });
      assert(await win.locator('.subscription-card[data-provider="kimi"]').evaluate((e) => e.classList.contains("flash") && e.getAnimations().find((a) => a.animationName === "flash")?.currentTime >= 600), "main-window quota refresh must preserve the remaining highlight");
      assert.equal(await win.evaluate(() => location.search.includes("tab=")), false, "the parameters are the page's own again");
      await visible(win, '.subscription-card[data-provider="kimi"]');

      // Same vendor, a different account: scroll within the tall vendor card.
      const id = "codex|other-5@例子.test";
      const account = await open("http://magpie.test/?view=usage&tab=usage&provider=codex&card=" + encodeURIComponent(id), { width: 900, height: 500 });
      await account.waitForFunction(() => document.querySelector('.subscription-card[data-provider="codex"]')?.classList.contains("flash"));
      assert.deepEqual(await account.evaluate(() => window.__scrolled.slice(-1)), [id]);
      await visible(account, '.subscription-account[data-card="codex|other-5@例子.test"]');
      assert.deepEqual(await account.evaluate(() => JSON.parse(localStorage.getItem("magpie.usageAccounts"))), { "codex\nother-5@例子.test": true });
      assert.equal(await account.evaluate(() => location.search.includes("card=")), false);
      await account.waitForFunction(() => !document.querySelector('.subscription-card[data-provider="codex"]').classList.contains("flash"));
      await visible(account, '.subscription-account[data-card="codex|other-5@例子.test"]');

      assert.deepEqual(errors, []);
    });
  }
}
