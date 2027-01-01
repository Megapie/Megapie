// Run with Node's test runner and Playwright on the module path; see README.md.
// Visible fields must use the app’s border and theme in settings and editors.
// Every language, Chromium and WebKit, light and dark, wide and narrow; no
// backend, the API is faked here.
// A provider's Other addresses and Connect to fields are
// the same field as the URL above them: its font, size, colours, border,
// padding, placeholder and focus ring. The rules named inputs only, so both
// boxes were drawn in the browser's own small monospace.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const relay = {
  id: "relay", name: "Relay", icon: "generic", chat: "https://relay.example.com/v1", responses: "", anthropic: "", catalog: "",
  models: [{ id: "model-a", name: "Model A", on: true }], agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…one" }, keyList: [], balanceToken: { takes: false, set: false },
  takesAddresses: true, takesResolve: true,
};
const codex = {
  id: "codex", name: "Codex", icon: "codex-color", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "GPT-6", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: { agent: "codex", agentName: "Codex", user: "me@example.com", plan: "PLUS", logins: [{ user: "me@example.com", plan: "PLUS", active: true, on: true }, { user: "two@example.com", plan: "PLUS", on: true }] },
};
const models = [{ id: "relay/model-a", name: "Model A", provider: "relay", providerName: "Relay", icon: "generic" }];
const groups = {
  models, pools: [], accounts: {}, gatewayKeys: [],
  groups: [{ id: "work", name: "Work", members: ["relay/model-a"], routing: "order", ready: true, accounts: [], memberInfo: [{ id: "relay/model-a", ready: true }] }],
};

function serve(lang, theme, web = true) {
  const settings = {
    theme, lang, tray: "panel", currency: "usd", textSize: 100, version: "test", dir: "/test", gateway: "http://127.0.0.1:3425",
    proxy: "", proxyNow: "none", proxySource: "none", lanURLs: [], visionModels: [], imageGenModels: [],
    redactWords: [], trayUsageEvery: 3,
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme, web })};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme } });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [relay, codex], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/groups") return json(groups);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const words = {
  en: { edit: "Edit" }, zh: { edit: "编辑" },
};

// each visible text field drawn as the browser's: an inset border (both
// engines' default), or white on the dark theme
const bare = (page, where, dark) => page.evaluate(([where, dark]) => {
  const out = [];
  for (const e of document.querySelectorAll("input, textarea")) {
    if (/^(checkbox|radio|range|hidden|file|color|button|submit)$/.test(e.type) || !e.getClientRects().length) continue;
    const s = getComputedStyle(e);
    const sides = [s.borderTopStyle, s.borderRightStyle, s.borderBottomStyle, s.borderLeftStyle];
    if (sides.some((x) => x === "inset" || x === "outset") || (dark && s.backgroundColor === "rgb(255, 255, 255)")) {
      out.push(`${where}: <${e.tagName.toLowerCase()} class="${e.className}" placeholder="${e.placeholder}"> ${sides[0]} ${s.backgroundColor}`);
    }
  }
  return out;
}, [where, dark]);

const unfold = (page, sel) => page.evaluate((sel) => { for (const d of document.querySelectorAll(sel)) d.open = true; }, sel);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(words)) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: every text field in Settings and the editors is MegaPie's own`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
        t.after(() => browser.close());
        const found = [], errors = [];
        for (const theme of ["dark", "light"]) {
          const dark = theme === "dark";
          const page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce", colorScheme: theme })).newPage();
          page.setDefaultTimeout(5000);
          page.setDefaultNavigationTimeout(60000);
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang, theme));
          await watchSettingsReads(page);
          for (const tab of ["general", "usage", "network", "privacy", "sync", "plugins", "about"]) {
            await page.goto(`http://magpie.test/?view=settings&tab=${tab}`);
            await page.locator(`#setTab-${tab}`).waitFor({ state: "attached" });
            await settingsDrawn(page);
            if (tab === "network") assert.equal(await page.locator("#proxySegs .opt").count(), 2);
            found.push(...await bare(page, `${theme} settings/${tab}`, dark));
          }
          for (const id of ["relay", "codex"]) {
            await page.goto(`http://magpie.test/?view=providers&edit=${id}`);
            await page.locator(".editor section.advanced").waitFor({ state: "attached" });
            if (id === "relay") await page.locator(".editor .address-add").click();
            await unfold(page, ".editor details");
            assert.equal(await page.locator(".editor .proxy-pick, .editor .acct-proxy").count(), 0);
            found.push(...await bare(page, `${theme} provider ${id}`, dark));
          }
          await page.goto("http://magpie.test/?view=groups");
          const card = page.locator(".rt-group", { hasText: "Work" });
          await card.waitFor();
          const title = card.locator(".sg-title");
          if (await title.getAttribute("aria-expanded") === "false") await title.click();
          await card.locator(".sg-details").waitFor();
          found.push(...await bare(page, `${theme} group editor`, dark));
          // the probe itself: a field nothing styles is caught here
          if (await page.evaluate(() => { const i = document.createElement("input"); i.className = "nothing-names-this"; document.querySelector(".sg-details").append(i); const s = getComputedStyle(i).borderTopStyle; i.remove(); return s === "inset"; })) found.push(`${theme}: a field nothing names falls back to the browser's look`);
        }
        assert.deepEqual(found, [], "fields drawn as the browser's:\n" + found.join("\n"));
        assert.deepEqual(errors, []);
      });
    }
  }
  for (const [web, width] of [[false, 980], [false, 560], [false, 420], [true, 360]]) for (const theme of ["light", "dark"]) {
    test(`${engine} ${web ? "phone" : "window"} ${width} ${theme}: a box of a few lines looks like the fields beside it`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce", colorScheme: theme })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      await page.route("**/*", serve("en", theme, web));
      await page.goto("http://magpie.test/?view=providers&edit=relay");
      await page.locator(".editor section.advanced").waitFor({ state: "attached" });
      await unfold(page, ".editor details");
      await page.locator(".editor .address-add").click();
      await page.locator(".editor textarea.resolve-rules").waitFor();
      const look = (sel, focused) => page.evaluate(async ([sel, focused]) => {
        const e = document.querySelector(sel);
        document.activeElement?.blur();
        if (focused) e.focus({ preventScroll: true });
        await Promise.all(e.getAnimations().map((a) => a.finished.catch(() => {})));
        const s = getComputedStyle(e), out = { placeholder: getComputedStyle(e, "::placeholder").color, outline: focused ? s.outlineStyle : "" };
        for (const k of ["fontFamily", "fontSize", "fontWeight", "color", "backgroundColor", "borderTopWidth", "borderTopStyle", "borderTopColor", "borderTopLeftRadius", "paddingLeft", "paddingRight", "boxShadow"]) out[k] = s[k];
        return out;
      }, [sel, focused]);
      const url = '.editor input[type="url"]';
      for (const box of [".editor .other-addresses input", ".editor textarea.resolve-rules"]) {
        for (const focused of [false, true]) assert.deepEqual(await look(box, focused), await look(url, focused), box + (focused ? ", typed in" : ""));
        assert.equal(await page.evaluate((box) => { const e = document.querySelector(box); return e.offsetWidth - e.parentElement.clientWidth; }, box), 0, box + " is as wide as its field");
      }
      assert.notEqual((await look(url, true)).boxShadow, "none", "a field typed in has its ring");
      const hint = await look(".editor .other-addresses input");
      assert.notEqual(hint.placeholder, hint.color, "an example in an empty box is fainter than what is typed");
    });
  }
}
