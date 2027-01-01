// Run with Node's test runner and Playwright on the module path; see README.md.
// /api/providers?last=1 omits sensitive fields (#1519). The editor
// must wait for the current list or Save can clear the provider's headers.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const SLOW = 1500; // the fresh read of the list
const codex = {
  id: "codex", name: "Codex", icon: "codex-color", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "GPT-6", on: true }], agents: [], fallback: [], headers: {}, keyList: [], maxConcurrency: 7,
  account: {
    agent: "codex", agentName: "Codex", user: "me@example.com", plan: "PLUS",
    logins: [
      { user: "me@example.com", plan: "PLUS", active: true, on: true },
      { user: "spare@example.com", plan: "PLUS", on: true },
      { user: "third@example.com", plan: "PLUS", on: true },
    ],
  },
};
const relay = {
  id: "relay", name: "Relay", icon: "generic", chat: "https://relay.example.com/v1", responses: "", anthropic: "", catalog: "",
  models: [{ id: "big", name: "", on: true }], agents: [], fallback: [], headers: { "X-Team": "t1" },
  key: { set: true, masked: "sk-…one" }, balanceToken: { takes: false, set: false },
  keyList: [{ id: "aaaaaaaaaa", name: "Team", masked: "sk-…one", on: true, active: true }, { id: "bbbbbbbbbb", name: "Spare", masked: "sk-…two", on: true }],
};
const list = (ps) => ({ providers: ps, presets: [], excluded: [], gateway: { running: true, window: true } });
const kept = (p) => ({ ...p, maxConcurrency: 2, headers: undefined, extraBody: undefined });

function serve(lang, posts, reads) {
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(url.searchParams.get("last") === "1" ? null : state);
    if (url.pathname === "/api/providers") {
      if (url.searchParams.get("last") === "1") return json({ ...list([kept(codex), kept(relay)]), last: true });
      await new Promise((r) => setTimeout(r, SLOW));
      reads.done++;
      return json(list([codex, relay]));
    }
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/provider/") && route.request().method() === "POST") {
      posts.push({ action: url.pathname.slice("/api/provider/".length), body: route.request().postDataJSON() });
      return json(list([codex, relay]));
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: { save: "Save" },
  zh: { save: "保存" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    const w = words[lang];
    const open = async (t, url) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 760 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const posts = [], reads = { done: 0 };
      await page.route("**/*", serve(lang, posts, reads));
      await page.goto("http://magpie.test/" + url);
      return { page, errors, posts, reads };
    };
    const editor = async (page, reads) => {
      await page.locator(".editor").waitFor({ timeout: SLOW + 5000 });
      assert.equal(reads.done, 1, "the editor was drawn before the fresh list was in");
      const adv = page.locator(".editor .advanced");
      await adv.waitFor();
      assert.equal(await page.locator(".editor .acct-proxy, .editor .proxy-pick").count(), 0);
    };
    const save = async (page, posts) => {
      const n = posts.length;
      await page.locator(".editor .bar").getByRole("button", { name: w.save, exact: true }).click();
      for (let i = 0; i < 50 && posts.length === n; i++) await page.waitForTimeout(50);
      assert.equal(posts.length, n + 1, "Save posted nothing");
      return posts.at(-1);
    };
    const codexSaved = async (page, posts) => {
      assert.equal(await page.locator('.editor .accts[data-provider="codex"] .acc[data-account-id]').count(), 3);
      const saved = await save(page, posts);
      assert.equal(saved.body.id, "codex");
      assert.equal(saved.body.maxConcurrency, codex.maxConcurrency);
      assert.ok(!Object.hasOwn(saved.body, "accountProxies") && !Object.hasOwn(saved.body, "proxy"));
    };

    test(`${engine} ${lang}: a window opened on Codex's editor opens it on the fresh list, and Save keeps the current concurrency limit`, async (t) => {
      const { page, errors, posts, reads } = await open(t, "?view=providers&edit=codex");
      await editor(page, reads);
      await codexSaved(page, posts);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang}: Codex opened from another page before the list is in keeps the current concurrency limit`, async (t) => {
      const { page, errors, posts, reads } = await open(t, "?view=agents");
      await page.waitForFunction(() => typeof openProvider === "function");
      await page.evaluate(() => openProvider("codex", { advanced: true }));
      await editor(page, reads);
      await codexSaved(page, posts);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang}: a provider with two keys keeps its headers, opened before the list is in`, async (t) => {
      const { page, errors, posts, reads } = await open(t, "?view=providers&edit=relay");
      await editor(page, reads);
      const saved = await save(page, posts);
      assert.equal(saved.body.id, "relay");
      assert.ok(!Object.hasOwn(saved.body, "accountProxies") && !Object.hasOwn(saved.body, "proxy"));
      assert.deepEqual(saved.body.headers, relay.headers);
      assert.deepEqual(errors, []);
    });
  }
}
