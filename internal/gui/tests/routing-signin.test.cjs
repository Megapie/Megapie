// Run with Node's test runner and Playwright on the module path; see README.md.
// The request route and the agent's own sign-in are separate (#209).
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const claude = {
  id: "claude", name: "Claude", icon: "anthropic", chat: "", responses: "", anthropic: "", catalog: "",
  signInMoves: { mode: "moves", share: 98, byMagpie: true },
  models: [{ id: "claude-opus-5-5", name: "Claude Opus 5.5", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: { agent: "claude", agentName: "Claude Code", user: "a@example.com", plan: "max", logins: [
    { user: "a@example.com", plan: "max", active: true, on: true },
    { user: "b@example.com", plan: "max", on: true },
  ] },
};

function serve(lang) {
  const providers = { providers: [claude], presets: [], excluded: [], gateway: { running: true, window: true } };
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const want = {
  en: { quota: "Quota first", order: "In order", moves: "When the account Claude Code is signed in to reaches 98%, MegaPie signs it in to the next ticked account with room. It stays on that one till it runs low too." },
  zh: { quota: "额度优先", order: "按顺序", moves: "Claude Code 登录的账号用到 98% 时，MegaPie 把它登录到下一个已勾选且有额度的账号。之后一直用这个账号，直到它的额度也快用完。" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: changing request routing keeps Claude Code's own sign-in threshold`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const context = await browser.newContext({ viewport: { width: 900, height: 760 }, reducedMotion: "reduce" });
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang));
      t.after(() => browser.close());
      await page.goto("http://magpie.test/?view=providers");
      await page.locator(".row.provider", { hasText: "Claude" }).click();
      const w = want[lang];
      const line = page.locator(".editor .auto-switch .sign-in-moves");
      await line.waitFor();
      assert.equal(await line.textContent(), w.moves);
      const route = page.locator(".editor .advanced");
      assert.equal(await route.getByRole("button", { name: w.quota, exact: true }).getAttribute("aria-pressed"), "true");
      const order = route.getByRole("button", { name: w.order, exact: true });
      await order.click();
      assert.equal(await order.getAttribute("aria-pressed"), "true");
      assert.ok(await line.isVisible());
      assert.equal(await line.textContent(), w.moves);
      assert.deepEqual(errors, []);
    });
  }
}
