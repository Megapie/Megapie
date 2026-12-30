const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const now = new Date();
const day = [now.getFullYear(), now.getMonth() + 1, now.getDate()].map((n) => String(n).padStart(2, "0")).join("-");
const at = (i) => new Date(now.getTime() - (i + 1) * 60e3).toISOString();
const key = { id: "deepseek", provider: "deepseek", name: "DeepSeek", kind: "provider", model: "deepseek-chat" };
const routes = [{ id: 101, seq: 101, time: at(0), agent: "codex", model: "deepseek/deepseek-chat", provider: "deepseek", order: [key],
  tries: [{ id: key.id, model: "deepseek-chat", start: at(0), done: true, status: 200, ms: 900 }],
  done: true, status: 200, ms: 900, tokens: 300, served: "deepseek-chat" }];
const calls = [{ id: 30, time: at(0), agent: "codex", model: "deepseek/deepseek-chat", from: "chat", to: "chat", status: 200, ms: 900, route: 101, usage: { input: 280, output: 20 } }];
const headers = { request: { "User-Agent": ["codex"] }, upstream: [{ status: 200, request: { "Content-Type": ["application/json"] }, response: { "Content-Type": ["application/json"] } }] };

function settingsPayload(lang) {
  return {
    theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    noStats: false, trayUsage: "", trayUsages: [], trayUsageEvery: 3, vision: "", imageGen: "",
    version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    web: true, gatewayMode: "on", gatewayOn: true, gatewayWhy: "on",
  };
}

function serve(lang, seen) {
  let cur = settingsPayload(lang);
  cur.archive = { on: false, folder: "~/archive", cap: 1 << 30 };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data, status = 200) => route.fulfill({ json: data, status });
    const hidden = !cur.archive.on;
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,gateway:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: cur, fx: cur.fx, gatewayMode: true, gatewayWhy: "on" });
    if (url.pathname === "/api/settings") return json(cur);
    if (url.pathname === "/api/settings/archive") {
      const b = req.postDataJSON();
      seen.saves.push(b);
      cur.archive.on = b.on;
      return json(cur.archive);
    }
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) await new Promise((r) => setTimeout(r, 20e3));
      return json({ mine: true, now: now.toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [{ day, requests: routes.length }], routes: url.searchParams.get("day") ? routes : [] });
    if (url.pathname === "/api/gateway/call") {
      seen.calls.push(url.search);
      // shown, the ring has moved on from the request
      return hidden ? json({ hidden: true, headers }) : json({ error: "This request is no longer in the recent calls." }, 404);
    }
    if (url.pathname === "/api/context/text" || url.pathname === "/api/context/reply") return json({ archive: hidden ? "hidden" : "off" }, 404);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, mine: true, url: "http://127.0.0.1:3999", calls, groups: [], archive: { on: false } } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const want = {
  en: { none: "MegaPie keeps none of what requests said", last: "MegaPie keeps the request and response of only the last 40 requests, until it quits.", goneOn: "Request archive is on, but this request isn" },
  zh: { none: "MegaPie 不保留请求的任何内容", last: "MegaPie 只保留最近 40 个请求的请求体和响应体，且退出后不再保留。", goneOn: "「请求存档」已开启，但存档里没有这个请求" },
};

// no left-border accent in it, nor anything running out of the window
const look = (loc) => loc.evaluate((b) => ({
  accent: [b, ...b.querySelectorAll("*")].filter((e) => { const s = getComputedStyle(e); return s.borderLeftWidth !== "0px" && s.borderLeftWidth !== s.borderRightWidth; }).map((e) => e.className),
  out: [b, ...b.querySelectorAll("*")].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.right > document.documentElement.clientWidth + 0.5; }).map((e) => e.className),
  sideways: document.scrollingElement.scrollWidth > document.documentElement.clientWidth,
}));
const clean = { accent: [], out: [], sideways: false };

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(want)) {
    test(`${engine} ${lang}: gateway mode keeps request content off, with nothing leading to it`, async (t) => {
      const w = want[lang];
      const seen = { saves: [], calls: [] };
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const context = await browser.newContext({ viewport: { width: 440, height: 900 }, reducedMotion: "reduce" });
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, seen));
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-gateway-mode-request-text.png`), fullPage: true });
        }
        await browser.close();
      });
      const tap = (loc) => loc.click();
      const quiet = async (loc) => {
        assert.equal((await loc.innerText()).trim(), w.none);
        assert.equal(await loc.locator("button, a").count(), 0, "a way to the switch");
      };

      // the Routing page's request: none of it, and nothing to turn on
      await page.goto("http://magpie.test/?view=routing");
      await page.locator(".rt-day").nth(1).waitFor({ state: "visible", timeout: 15000 });
      await page.locator(".rt-day").nth(1).click();
      await page.locator(".rt-req").first().waitFor();
      await page.locator(".rt-req").first().click();
      const b = page.locator(".rt-log-head .rt-bodies-b");
      await b.waitFor();
      await tap(b);
      const note = page.locator(".rt-bodies .call-hidden");
      await note.waitFor();
      await quiet(note);
      assert.equal(await page.locator(".rt-bodies .call-wire").count(), 1, "the headers are still there");
      assert.deepEqual(await look(page.locator(".rt-bodies")), clean);

      // the context card's text view
      await page.waitForFunction(() => typeof window.openCtxText === "function");
      await page.evaluate((r) => window.openCtxText(r, "tools"), { id: 101, time: routes[0].time });
      const gone = page.locator("#modal .ctx-view .ctx-view-gone");
      await gone.waitFor();
      await quiet(gone);
      await page.keyboard.press("Escape");
      await page.locator("#modal").waitFor({ state: "hidden" });

      // the Gateway page's Recent calls: the call listed, its bodies not
      await page.evaluate(() => show("gateway"));
      const item = page.locator("#activity .call-item").first();
      await item.waitFor();
      assert.match(await item.innerText(), /deepseek-chat/);
      await item.locator(".call").click();
      const hiddenCall = item.locator(".call-hidden");
      await hiddenCall.waitFor();
      await quiet(hiddenCall);
      assert.equal(await item.locator(".call-body").count(), 0);
      assert.deepEqual(await look(item), clean);

      // Settings › Privacy & Security: the switch reads Off, and On is the admin's
      // own choice
      await page.locator("#prefs").click();
      await openPart(page, "privacy");
      const row = page.locator("#requestArchive");
      const toggle = row.locator("[role=switch]");
      await row.waitFor();
      assert.equal(await toggle.getAttribute("aria-checked"), "false");
      assert.deepEqual(await look(row), clean);
      assert.equal(seen.saves.length, 0);
      await toggle.click();
      await row.locator('[role=switch][aria-checked="true"]:enabled').waitFor();
      assert.deepEqual(seen.saves.at(-1), { on: true });

      // the server's answer read back: shown now
      await page.waitForFunction(() => prefs.archive.on);

      await page.evaluate(() => show("routing"));
      const left = page.locator(".rt-bodies .rt-bodies-gone");
      await left.waitFor();
      assert((await left.innerText()).startsWith(w.last));
      assert((await left.innerText()).includes(w.goneOn));

      assert.deepEqual(errors, []);
    });
  }
}
