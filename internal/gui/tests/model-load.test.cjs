// Run with Node's test runner and Playwright on the module path; see README.md.
// A model's load, as its plugin reports it (magpie.load, axelburks on
// Discord: our vendor's busy models make requests queue, and the load put
// in the model's name only changed when the list did): a small grey
// number by the model on the provider editor's chips, its title saying
// what it is; a model with no load reported shows none. One whose
// accounts differ shows the least to the most busy, its title each
// account's (Axel Burks on Discord: each account's load is its own), and
// one a lone account serves names it too.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const fetched = new Date(Date.now() - 3600e3).toISOString();
const inhouse = {
  id: "inhouse", name: "In-house", icon: "generic", host: "llm.example.com", chat: "https://llm.example.com/v1", responses: "", anthropic: "", catalog: "",
  models: [
    { id: "big", name: "Big", on: false, load: 87.4 },
    { id: "small", name: "Small", on: false, load: 0 },
    { id: "quiet", name: "Quiet", on: false },
    { id: "queued", name: "Queued", on: false, load: 180.2 },
    { id: "pooled", name: "Pooled", on: false, load: 18.2, loadTo: 60, loads: [{ user: "work@example.com", load: 60 }, { user: "home@example.com", load: 18.2 }] },
    { id: "lone", name: "Lone", on: false, load: 28, loads: [{ user: "account1", load: 28 }] },
  ],
  chosen: [], fetched, agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…one" }, keyList: [], balanceToken: { takes: false, set: false }, proxy: "",
};

function settingsPayload(over) {
  return {
    theme: "light", lang: "en", tray: "panel", quotaLeft: false, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    codexWarmup: "", claudeWarmup: "", codexWarmAt: "", claudeWarmAt: "", noStats: false,
    trayUsage: "", trayUsageEvery: 3, vision: "", imageGen: "",
    version: "0.1.1220", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [], lan: false, lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    ...over,
  };
}

function server(lang) {
  const cur = settingsPayload({ lang });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/providers") return json({ providers: [inhouse], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/settings") return json(cur);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/agents/cli") return json({ agents: {}, pending: false });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const want = {
  en: { lone: "28% busy now, as its plugin says\naccount1: 28%", busy: "87% busy now, as its plugin says", span: "18–60% busy now over its accounts, as its plugin says\nwork@example.com: 60%\nhome@example.com: 18%", queued: "180% busy now, as its plugin says", idle: "0% busy now, as its plugin says" },
  zh: { lone: "插件报告当前负载 28%\naccount1：28%", busy: "插件报告当前负载 87%", span: "插件报告各账号当前负载 18–60%\nwork@example.com：60%\nhome@example.com：18%", queued: "插件报告当前负载 180%", idle: "插件报告当前负载 0%" },
};
async function open(engine, width, t, name) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  const page = await (await browser.newContext({ viewport: { width, height: 420 }, reducedMotion: "reduce" })).newPage();
  t.after(async () => {
    if (process.env.ARTIFACT_DIR) {
      await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
      await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${width}-${name}.png`) });
    }
    await browser.close();
  });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  return page;
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [390, 900]) {
    for (const lang of Object.keys(want)) {
      const w = want[lang];
      test(`${engine} ${width} ${lang}: a model's load shows by it`, async (t) => {
        const page = await open(engine, width, t, `${lang}-model-load`);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang));
        await page.goto("http://magpie.test/?view=providers");
        const editor = page.locator("#modal:not([hidden]) .editor");
        await page.locator(".row.provider", { hasText: "In-house" }).click();
        await editor.locator(".mchips .mchip").first().waitFor();
        const chips = await editor.locator(".mchips .mchip").evaluateAll((cs) => cs.map((c) => {
          const b = [...c.querySelectorAll(".badge")].find((x) => /%$/.test(x.textContent));
          return [c.querySelector("span").textContent, b ? [b.textContent, b.title] : null];
        }));
        assert.deepEqual(chips, [["Big", ["87%", w.busy]], ["Small", ["0%", w.idle]], ["Quiet", null], ["Queued", ["180%", w.queued]], ["Pooled", ["18–60%", w.span]], ["Lone", ["28%", w.lone]]]);
        // past 100 for a vendor that queues: the badge holds it on one line
        const q = await editor.locator(".mchip .badge", { hasText: "180%" }).evaluate((b) => [b.scrollWidth <= b.clientWidth + 1, b.getClientRects().length]);
        assert.deepEqual(q, [true, 1]);
        // grey and small as the context badge, no colour of its own
        const look = await editor.locator(".mchip .badge", { hasText: "87%" }).evaluate((b) => {
          const s = getComputedStyle(b), ctx = document.createElement("span");
          ctx.className = "badge ctx";
          b.parentNode.append(ctx);
          const c = getComputedStyle(ctx), out = [s.color === c.color, s.backgroundColor === c.backgroundColor, s.fontSize, s.backgroundImage];
          ctx.remove();
          return out;
        });
        assert.deepEqual(look, [true, true, "9px", "none"]);
        const border = await page.evaluate(() => [...document.querySelectorAll(".mchip, .mchip *")].map((e) => getComputedStyle(e).borderLeftWidth).filter((b) => parseFloat(b) > 1));
        assert.deepEqual(border, [], "no border stripes");
        assert(await editor.evaluate((e) => e.scrollWidth <= e.clientWidth + 1), "the editor scrolls sideways");
        assert.deepEqual(errors, []);
      });

    }
  }
}
