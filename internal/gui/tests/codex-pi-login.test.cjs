const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const account = () => ({
  id: "codex", name: "ChatGPT", icon: "openai", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "GPT-6", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: {
    agent: "codex", agentName: "Codex", user: "live@example.com", plan: "plus", logins: [
      { user: "live@example.com", plan: "plus", active: true, on: true },
      { user: "spare@example.com", plan: "plus", on: true },
      { user: "pis@example.com", plan: "plus", on: true, pi: true },
    ],
  },
});

function serve(lang, posted) {
  const providers = { providers: [account()], presets: [], excluded: [], gateway: { running: true, window: true } };
  const state = { agents: [{ id: "pi", name: "Pi", path: "/test/pi", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (route.request().method() === "POST" && (url.pathname.startsWith("/api/login/") || url.pathname.startsWith("/api/provider/"))) {
      const body = route.request().postDataJSON();
      posted.push([url.pathname, body]);
      return json(providers);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const f = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(f)];
    await route.fulfill({ body: await fs.readFile(f), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"])) {
    const open = async (t, posted) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 760 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, posted));
      await page.goto("http://magpie.test/?view=providers");
      await page.locator(".row.provider", { hasText: "ChatGPT" }).click();
      await page.locator(".editor .acc").first().waitFor();
      const row = (u) => page.locator(".editor .acc", { hasText: u });
      return { page, errors, row };
    };

    test(`${engine} ${lang}: Codex account options leave Pi sign-in alone`, async (t) => {
      const posted = [];
      const { page, errors, row } = await open(t, posted);
      const spare = row("spare@example.com");
      await spare.locator(".acc-more").click();
      await spare.locator(".acc-access-only").waitFor();
      assert.equal(await page.locator(".acc-pi, .pi-auto-switch").count(), 0);
      assert.deepEqual(posted, []);
      assert.deepEqual(errors, []);
    });
  }
}
