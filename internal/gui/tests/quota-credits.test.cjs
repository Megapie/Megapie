// Run with Node's test runner and Playwright on the module path; see README.md.
// #659: an account whose allowance is counted in credits (WorkBuddy) says
// the credits beside the share — on the Routing page's stage and in its
// list of what each account did, and on the Usage page's card: how many
// are used when the share says used, how many are left when it says left.
// An account counted in shares alone says the share only. English and
// Chinese; no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
const accts = [
  { id: "wb-1", provider: "workbuddy", name: "WorkBuddy", who: "李雷", kind: "account", model: "deepseek-v4.1-flash", known: true, used: 71, amount: 3550, limit: 5000, unit: "credits", plan: "Free" },
  { id: "wb-2", provider: "workbuddy", name: "WorkBuddy", who: "韩梅梅", kind: "account", model: "deepseek-v4.1-flash", known: true, used: 0, plan: "Free" },
];
const route = {
  id: 7, seq: 7, time: iso(now - 2000), agent: "pi", model: "deepseek-v4.1-flash", provider: "workbuddy", done: true, status: 200, ms: 900, tokens: 1500,
  order: accts, tries: [{ id: "wb-2", model: "deepseek-v4.1-flash", start: iso(now - 2000), done: true, ms: 800, status: 200 }],
};
const quotas = [
  { provider: "workbuddy", name: "WorkBuddy", icon: "workbuddy-color", plan: "Free", user: "李雷", windows: [{ name: "Credits", used: 71, display: "3550 / 5000", amount: 3550, limit: 5000, unit: "credits" }] },
  { provider: "codex", name: "Codex", icon: "openai", plan: "Plus", user: "me@example.com", windows: [{ name: "5 hours", used: 20 }] },
];

function serve(lang) {
  const settings = { lang, theme: "light", currency: "usd" };
  const state = { agents: [{ id: "pi", name: "Pi", path: "/test/pi", fields: [] }], profiles: [], settings };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 7, totals: { requests: 1, rerouted: 0, errors: 0 }, routes: [route] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/usage/quotas") return json(quotas);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await r.fulfill({ body: await fs.readFile(file), contentType }); } catch { await r.fulfill({ status: 404, body: "" }); }
  };
}

const words = {
  en: {
    used: { stage: "3,550 / 5,000 credits · 71% used", plain: "0% used", card: "3,550 / 5,000 credits · 71% used", codex: "20% used" },
  },
  zh: {
    used: { stage: "3,550 / 5,000 积分 · 已用 71%", plain: "已用 0%", card: "3,550 / 5,000 积分 · 已用 71%", codex: "已用 20%" },
  },
};
const squash = (s) => s.replace(/\s+/g, " ").trim();

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    const w = words[lang].used;
    test(`${engine} ${lang}: WorkBuddy's credits used beside the share`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      let page;
      t.after(async () => {
        if (process.env.ARTIFACT_DIR && page) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-used-credits.png`) });
        }
        await browser.close();
      });
      page = await (await browser.newContext({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang));

      // the Routing page: the stage, and what each account did
      await page.goto("http://magpie.test/?view=routing");
      const stage = (who) => page.locator("li", { has: page.locator(".who", { hasText: who }) }).first();
      await stage("李雷").locator("em").filter({ hasText: w.stage }).waitFor();
      assert.equal(squash(await stage("李雷").locator("em").textContent()), w.stage);
      assert.equal(await stage("李雷").locator(".bar i").evaluate((i) => i.style.width), "71%");

      // the Usage page's card
      await page.goto("http://magpie.test/?view=usage");
      const card = page.locator(".subscription-card", { hasText: "WorkBuddy" });
      const n = card.locator(".quota-n").first();
      await n.waitFor();
      assert.equal(squash(await n.textContent()), w.card);
      assert.equal(squash(await page.locator(".subscription-card", { hasText: "Codex" }).locator(".quota-n").first().textContent()), w.codex);
      assert.deepEqual(errors, []);
    });
  }
}
