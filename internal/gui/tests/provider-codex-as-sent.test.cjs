// Run with Node's test runner and Playwright on the module path; see README.md.
// #1758: a relay that takes only Codex's own requests turned away the ones
// magpie fits to another backend (10014). The editor of a provider with a
// Responses API has under Advanced "Send as Codex wrote them", off by
// default. In every language, wide and narrow.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const base = {
  icon: "generic", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "m1", name: "M1", on: true }], agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…1234" }, keyList: [], balanceToken: { takes: false, set: false }, proxy: "", searches: false, unredacted: false, passUserAgent: true,
};
const relay = { ...base, id: "relay", name: "Responses Relay", responses: "https://relay.example.com/v1", carriesCompaction: true };
const chat = { ...base, id: "chatonly", name: "Chat Relay", chat: "https://chat.example.com/v1" };
const on = { ...relay, id: "strict", name: "Strict Relay", codexAsSent: true };
const account = {
  ...base, id: "codex", name: "Codex", icon: "codex-color", responses: "https://chatgpt.com/backend-api/codex", carriesCompaction: true,
  account: { agent: "codex", agentName: "Codex", user: "me@example.com", plan: "PLUS", logins: [{ user: "me@example.com", plan: "PLUS", active: true, on: true }] },
};

function serve(lang, posts) {
  const providers = { providers: [relay, chat, on, account], presets: [], excluded: [], gateway: { running: true, window: true } };
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/provider/") && route.request().method() === "POST") {
      posts.push({ action: url.pathname.slice("/api/provider/".length), body: route.request().postDataJSON() });
      return json(providers);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: { tick: "Send as Codex wrote them", save: "Save" },
  zh: { tick: "原样转发", save: "保存" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(words)) {
    for (const width of [1100, 420]) {
      const w = words[lang];
      const open = async (t, name) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-${name}-as-sent.png`), fullPage: true });
          }
          await browser.close();
        });
        const page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const posts = [];
        await page.route("**/*", serve(lang, posts));
        await page.goto("http://magpie.test/?view=providers");
        await page.locator(".row.provider", { hasText: name }).click();
        await page.locator(".editor .advanced").waitFor();
        await page.locator(".editor .bar").waitFor();
        return { page, errors, posts };
      };
      const row = (page) => page.locator(".editor label.tick", { hasText: w.tick });
      const box = (page) => row(page).locator("input");
      const save = async (page, posts) => {
        const n = posts.length;
        await page.locator(".editor .bar").getByRole("button", { name: w.save, exact: true }).click();
        for (let i = 0; i < 50 && posts.length === n; i++) await page.waitForTimeout(50);
        return posts.at(-1);
      };

      test(`${engine} ${lang} ${width}: a Responses relay is set to get Codex's requests as sent`, async (t) => {
        const { page, errors, posts } = await open(t, "Responses Relay");
        assert.equal(await row(page).isVisible(), true);
        assert.equal(await box(page).isChecked(), false, "opens off");
        await box(page).scrollIntoViewIfNeeded();
        const r = await row(page).boundingBox();
        assert.ok(r.width > 30 && r.x >= 0 && r.x + r.width <= width, `the row fits: ${JSON.stringify(r)}`);
        await box(page).check();
        const saved = await save(page, posts);
        assert.equal(saved.body.id, "relay");
        assert.equal(saved.body.codexAsSent, true);
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: one saved on opens ticked, and is taken off`, async (t) => {
        const { page, errors, posts } = await open(t, "Strict Relay");
        assert.equal(await row(page).isVisible(), true);
        assert.equal(await box(page).isChecked(), true);
        await box(page).scrollIntoViewIfNeeded();
        await box(page).uncheck();
        assert.equal((await save(page, posts)).body.codexAsSent, false);
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: a Chat Completions relay and a ChatGPT account have no such row`, async (t) => {
        for (const name of ["Chat Relay", "Codex"]) {
          const { page, errors } = await open(t, name);
          assert.equal(await row(page).isVisible(), false, name);
          assert.deepEqual(errors, []);
        }
      });
    }
  }
}
