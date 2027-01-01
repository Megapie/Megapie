// Run with Node's test runner and Playwright on the module path; see README.md.
// #5781 (faithleysath, from matrix0487 on Discord), #10309, #10767 (jacpty):
// a provider that supports the Responses WebSocket has a "WebSocket" picker
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const futureISO = new Date(Date.now() + 25 * 60 * 1000).toISOString();
const base = {
  icon: "generic", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "gpt-6", on: true }], agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…one" }, keyList: [], balanceToken: { takes: false, set: false }, proxy: "", searches: false,
};
const relay = { ...base, id: "relay", name: "Relay Hub", responses: "http://relay.example/v1", takesSocket: true, socketDefault: false, socket: "" };
const secure = { ...base, id: "secure", name: "Secure Hub", responses: "https://secure.example/v1", takesSocket: true, socketDefault: false, socket: "" };
const remote = { ...base, id: "office", name: "Office MegaPie", preset: "remote-magpie", responses: "https://magpie.example/v1", takesSocket: true, socketDefault: false, socket: "" };
const kept = { ...base, id: "kept", name: "Kept Hub", responses: "https://kept.example/v1", takesSocket: true, socketDefault: false, socket: "auto" };
const oai = {
  ...base, id: "oai", name: "OpenAI Key", responses: "https://api.openai.com/v1",
  takesSocket: true, socketDefault: true, socket: "",
  socketFallback: { reason: "403 Forbidden", until: futureISO },
};
const chat = { ...base, id: "chat", name: "Chat Hub", chat: "https://chat.example/v1", takesSocket: false };
// Mistral's Responses API has no socket (provider.TakesSocket)
const mistral = { ...base, id: "mistral", name: "Mistral", preset: "mistral", chat: "https://api.mistral.ai/v1", responses: "https://api.mistral.ai/v1", takesSocket: false, socket: "" };
const codex = {
  id: "codex", name: "Codex", icon: "codex-color", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "GPT-6", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: { agent: "codex", agentName: "Codex", user: "me@example.com", plan: "PLUS", logins: [{ user: "me@example.com", plan: "PLUS", active: true, on: true }] },
  proxy: "", takesSocket: true, socketDefault: true, socket: "",
  socketFallback: { reason: "upgrade rejected", until: futureISO },
};
const claude = {
  id: "claude", name: "Claude", icon: "claude-color", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: { agent: "claude", agentName: "Claude Code", user: "me@example.com", plan: "PRO", logins: [{ user: "me@example.com", plan: "PRO", active: true, on: true }] },
  proxy: "", takesSocket: false,
};

function serve(lang, posts) {
  const providers = { providers: [relay, secure, remote, kept, oai, chat, mistral, codex, claude], presets: [], excluded: [], gateway: { running: true, window: true } };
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

const strings = [
  "WebSocket",
  "On",
  "Off",
  "Default ({mode})",
  "Follow the provider default for streaming over WebSocket",
  "Use this provider's default: HTTP only",
  "Use WebSocket for supported requests. Return connection errors to the client.",
  "HTTP only",
];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      const open = async (t, name) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        let page;
        t.after(async () => {
          if (process.env.ARTIFACT_DIR && page) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-${name}-socket.png`), fullPage: true });
          }
          await browser.close();
        });
        page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const posts = [];
        await page.route("**/*", serve(lang, posts));
        await page.goto("http://magpie.test/?view=providers");
        const w = await page.evaluate(([lang, ks]) => Object.fromEntries(ks.map((k) => [k, (I18N[lang] || {})[k] || k])), [lang, [...strings, "Save", "Cancel", "Close"]]);
        await page.locator(".row.provider", { hasText: name }).click();
        await page.locator(".editor .bar").waitFor();
        return { page, errors, posts, w };
      };
      const adv = (page) => page.locator(".editor .advanced");
      const unfold = async (page) => {
        await adv(page).waitFor();
      };
      const pick = (page) => page.locator(".editor .socket-pick");
      const fallback = (page) => page.locator(".editor .socket-fallback");
      const exact = (s) => new RegExp("^" + s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$");
      const choose = async (page, label) => {
        await pick(page).scrollIntoViewIfNeeded();
        await pick(page).click();
        const menu = page.locator(".proto-menu.sess-menu");
        await menu.waitFor({ state: "visible" });
        await menu.locator("button.pm-item", { has: page.locator(".pm-name", { hasText: exact(label) }) }).click();
        await menu.waitFor({ state: "detached" });
      };
      const save = async (page, posts, w) => {
        const n = posts.length;
        await page.locator(".editor .bar").getByRole("button", { name: w.Save, exact: true }).click();
        for (let i = 0; i < 50 && posts.length === n; i++) await page.waitForTimeout(50);
        return posts.at(-1);
      };
      const defLabel = (w, on) => w["Default ({mode})"].replace("{mode}", on ? w.On : w.Off);

      test(`${engine} ${lang} ${width}: a Responses provider picks default / on / off under Advanced`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Relay Hub");
        if (lang !== "en") {
          const missing = await page.evaluate(([lang, ks]) => ks.filter((k) => !(I18N[lang] || {})[k]), [lang, strings]);
          assert.deepEqual(missing, [], `every string has its ${lang}`);
        }
        await unfold(page);
        await pick(page).waitFor({ state: "visible" });
        assert.equal(await adv(page).locator(".socket-pick").count(), 1, "the picker is under Advanced");
        await pick(page).scrollIntoViewIfNeeded();
        assert.equal(await pick(page).getAttribute("data-value"), "", "opens as saved default");
        assert.equal((await pick(page).innerText()).trim(), defLabel(w, false));
        assert.equal(await fallback(page).isVisible(), false, "no fallback notice when none is active");
        const r = await pick(page).boundingBox();
        assert.ok(r.width > 60 && r.x >= 0 && r.x + r.width <= width, `the picker fits: ${JSON.stringify(r)}`);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, "no sideways scroll");

        await pick(page).click();
        const menu = page.locator(".proto-menu.sess-menu");
        await menu.waitFor({ state: "visible" });
        assert.equal(await menu.locator("button.pm-item").count(), 3);
        await menu.locator("button.pm-item", { has: page.locator(".pm-name", { hasText: exact(w.On) }) }).click();
        await menu.waitFor({ state: "detached" });
        assert.equal(await pick(page).getAttribute("data-value"), "on");
        await page.waitForFunction((want) => document.querySelector(".editor .bar .ed-cancel")?.textContent === want, w.Cancel);
        let saved = await save(page, posts, w);
        assert.equal(saved.action, "save");
        assert.equal(saved.body.id, "relay");
        assert.equal(saved.body.socket, "on");
        await page.locator(".editor .bar").waitFor({ state: "detached" });
        await page.locator(".row.provider", { hasText: "Relay Hub" }).click();
        await page.locator(".editor .bar").waitFor();
        await unfold(page);
        await pick(page).waitFor({ state: "visible" });
        await choose(page, w.Off);
        assert.equal(await pick(page).getAttribute("data-value"), "off");
        saved = await save(page, posts, w);
        assert.equal(saved.body.socket, "off");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: legacy auto opens Advanced as On and returns to default`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Kept Hub");
        await adv(page).waitFor();
        await pick(page).waitFor({ state: "visible" });
        assert.equal(await pick(page).getAttribute("data-value"), "on");
        assert.equal((await pick(page).innerText()).trim(), w.On);
        let saved = await save(page, posts, w);
        assert.equal(saved.body.socket, "auto", "saving leaves the existing value as it was");
        await page.locator(".editor .bar").waitFor({ state: "detached" });
        await page.locator(".row.provider", { hasText: "Kept Hub" }).click();
        await page.locator(".editor .bar").waitFor();
        await adv(page).waitFor();
        await pick(page).waitFor({ state: "visible" });
        await choose(page, defLabel(w, false));
        saved = await save(page, posts, w);
        assert.equal(saved.body.id, "kept");
        assert.equal(saved.body.socket, "", "Default clears the override");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: OpenAI Key defaults to WebSocket and ignores old fallback state`, async (t) => {
        const { page, errors, posts, w } = await open(t, "OpenAI Key");
        await unfold(page);
        await pick(page).waitFor({ state: "visible" });
        assert.equal(await pick(page).getAttribute("data-value"), "");
        assert.equal((await pick(page).innerText()).trim(), defLabel(w, true));
        assert.equal(await fallback(page).count(), 0);

        await choose(page, w.Off);
        assert.equal(await fallback(page).isVisible(), false, "fallback notice hides in Off");
        let saved = await save(page, posts, w);
        assert.equal(saved.body.id, "oai");
        assert.equal(saved.body.socket, "off");

        await page.locator(".editor .bar").waitFor({ state: "detached" });
        await page.locator(".row.provider", { hasText: "OpenAI Key" }).click();
        await page.locator(".editor .bar").waitFor();
        await unfold(page);
        await pick(page).waitFor({ state: "visible" });
        await choose(page, w.On);
        await choose(page, defLabel(w, true));
        assert.equal(await fallback(page).count(), 0);
        saved = await save(page, posts, w);
        assert.equal(saved.body.socket, "");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: https relay and remote MegaPie open Default (Off)`, async (t) => {
        {
          const { page, errors, posts, w } = await open(t, "Secure Hub");
          await unfold(page);
          await pick(page).waitFor({ state: "visible" });
          assert.equal((await pick(page).innerText()).trim(), defLabel(w, false), "a relay defaults to Off (#10309)");
          await choose(page, w.On);
          let saved = await save(page, posts, w);
          assert.equal(saved.body.id, "secure");
          assert.equal(saved.body.socket, "on");
          assert.deepEqual(errors, []);
        }
        {
          const { page, errors, posts, w } = await open(t, "Office MegaPie");
          await unfold(page);
          await pick(page).waitFor({ state: "visible" });
          assert.equal((await pick(page).innerText()).trim(), defLabel(w, false), "remote MegaPie defaults to Off");
          const saved = await save(page, posts, w);
          assert.equal(saved.body.id, "office");
          assert.equal(saved.body.socket, "");
          assert.deepEqual(errors, []);
        }
      });

      test(`${engine} ${lang} ${width}: built-in Codex has WebSocket picker without fallback status; non-socket providers have none`, async (t) => {
        {
          const { page, errors, posts, w } = await open(t, "Codex");
          await unfold(page);
          await pick(page).waitFor({ state: "visible" });
          assert.equal((await pick(page).innerText()).trim(), defLabel(w, true));
          assert.equal(await fallback(page).count(), 0);
          await choose(page, w.On);
          assert.equal(await fallback(page).isVisible(), false);
          const saved = await save(page, posts, w);
          assert.equal(saved.body.id, "codex");
          assert.equal(saved.body.socket, "on");
          assert.deepEqual(errors, []);
        }
        {
          const { page, errors, posts, w } = await open(t, "Chat Hub");
          await unfold(page);
          assert.equal(await pick(page).isVisible(), false);
          const saved = await save(page, posts, w);
          assert.equal("socket" in saved.body, false, `sent: ${JSON.stringify(saved.body)}`);
          assert.deepEqual(errors, []);
        }
        {
          const { page, errors, posts, w } = await open(t, "Mistral");
          await unfold(page);
          assert.equal(await pick(page).isVisible(), false, "Mistral's Responses API has no socket");
          const saved = await save(page, posts, w);
          assert.equal("socket" in saved.body, false, `sent: ${JSON.stringify(saved.body)}`);
          assert.deepEqual(errors, []);
        }
        {
          const { page, errors, posts, w } = await open(t, "Claude");
          await unfold(page);
          assert.equal(await pick(page).isVisible(), false, "non-Codex account has no WebSocket row");
          const saved = await save(page, posts, w);
          assert.equal("socket" in saved.body, false, `sent: ${JSON.stringify(saved.body)}`);
          assert.deepEqual(errors, []);
        }
      });
    }
  }
}
