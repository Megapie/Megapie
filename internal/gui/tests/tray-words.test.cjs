// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

const quotas = [
  { provider: "claude", name: "Claude Code", icon: "claude-color", user: "a@b.c", plan: "Max",
    windows: [{ name: "5-hour", used: 42 }, { name: "Weekly", used: 18 }] },
];

const want = {
  "en": ["Menu bar", "Tray", "Display content", "Show cost"],
  "zh": ["菜单栏", "托盘", "显示内容", "显示金额"],
};

function settingsPayload(over) {
  return {
    theme: "light", lang: "en", tray: "panel", quotaLeft: false, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    codexWarmup: "", claudeWarmup: "", codexWarmAt: "", claudeWarmAt: "", noStats: false,
    trayUsage: "", trayUsages: [], vision: "", imageGen: "",
    version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    ...over,
  };
}

function server(lang, over) {
  let cur = settingsPayload({ lang, ...over });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") cur = { ...cur, ...req.postDataJSON() };
      return json(cur);
    }
    if (url.pathname === "/api/settings/quota-reads") {
      cur = { ...cur, quotaReads: req.postDataJSON().reads };
      return json(cur);
    }
    if (url.pathname === "/api/usage/quotas") return json(quotas);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const names = (page) => page.locator("#menuBarPrefs .adv-title, #trayUsageRow .name, #trayCostRow .name").allTextContents();
// every text of the Usage part but the Mac's own rows, which other systems hide
const words = (page) => page.evaluate(() => [...document.querySelectorAll("#setPage-usage .name, #setPage-usage .sub")]
  .filter((e) => !e.closest("#trayLogosRow, #trayBirdRow")).map((e) => e.textContent));

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(want))) {
    test(`${engine} ${lang}: the menu bar on a Mac, the tray elsewhere`, async (t) => {
      const w = want[lang];
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      for (const platform of ["MacIntel", "Win32", "Linux x86_64"]) {
        await t.test(platform, async () => {
          const errors = [];
          const context = await browser.newContext({ viewport: { width: 1100, height: 700 }, reducedMotion: "reduce" });
          const page = await context.newPage();
          page.setDefaultTimeout(5000);
          page.setDefaultNavigationTimeout(60000);
          page.on("pageerror", (e) => errors.push(e.message));
          await page.addInitScript((p) => Object.defineProperty(navigator, "platform", { get: () => p }), platform);
          await page.route("**/*", server(lang, { trayUsages: ["claude|a@b.c"], trayUsage: "claude|a@b.c" }));
          await page.goto("http://magpie.test/?view=usage");
          await page.locator("#prefs").click();
          await openPart(page, "usage");
          const mac = platform === "MacIntel";
          const expect = [mac ? w[0] : w[1], ...w.slice(2)];
          await page.waitForFunction((s) => document.querySelector("#menuBarPrefs .adv-title").textContent.trim() === s, expect[0]);
          assert.deepEqual(await names(page), expect);
          const said = (await words(page)).filter((s) => s.toLowerCase().includes(w[0].toLowerCase()));
          if (mac) assert(said.length > 0, "the Mac's descriptions say the menu bar");
          else assert.deepEqual(said, [], "no row says the menu bar on " + platform);
          await page.locator("#quotaReadsSegs button").nth(1).click();
          await page.waitForFunction(() => prefs.quotaReads === "asked");
          assert.deepEqual(await names(page), expect);
          assert.equal(await page.locator("#trayEveryRow, #trayCurrencyRow, #trayWindowsRow").count(), 0);
          await page.locator("#setQ").fill(expect[0]);
          await page.locator("#view-settings.set-searching").waitFor();
          for (const id of ["trayUsageRow", "trayCostRow", ...(mac ? ["trayLogosRow", "trayBirdRow"] : [])]) {
            assert(await page.locator("#" + id).isVisible(), expect[0] + " should find " + id);
          }
          assert.deepEqual(errors, []);
          await context.close();
        });
      }
    });
  }
}
