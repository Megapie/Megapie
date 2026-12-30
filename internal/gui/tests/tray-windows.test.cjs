// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

const quotas = [
  { provider: "claude", name: "Claude Code", icon: "claude-color", user: "a@b.c", plan: "Pro",
    windows: [{ name: "5 hours", used: 42, trayKind: "5h" }, { name: "7 days", used: 18, trayKind: "7d" }, { name: "Opus", used: 90, trayKind: "7d:opus", trayExtra: true }, { name: "Note", used: 0 }] },
  { provider: "copilot", name: "Copilot", icon: "githubcopilot", windows: [{ name: "Premium", used: 63, trayKind: "month" }] },
  { provider: "cursor", name: "Cursor", icon: "cursor", user: "c@d.e",
    windows: [{ name: "Weekly", used: 30, trayKind: "7d" }, { name: "Grok Bot", used: 64, trayKind: "7d:grok bot", trayExtra: true }, { name: "Total", used: 30, trayKind: "name:total", trayExtra: true }] },
  // an agy plugin's Antigravity card as withTrayKinds gives it: each
  // model's window, which mirrors its pool's and has no kind, and the two
  // pools' 7 days and 5 hours, named by kind with their pool (Goodwu)
  { provider: "agy", name: "Antigravity", icon: "antigravity-color", user: "g@h.i",
    windows: [{ name: "Claude Opus 5.5", family: "Claude", pool: "Claude & GPT", used: 40 }, { name: "Gemini 4 Hydrogen", family: "Gemini", pool: "Gemini", used: 12 },
      { name: "7 days", pool: "Claude & GPT", used: 40, aside: true, trayKind: "7d:claude & gpt · 7 days" }, { name: "5 hours", pool: "Claude & GPT", used: 20, aside: true, trayKind: "5h:claude & gpt · 5 hours" },
      { name: "7 days", pool: "Gemini", used: 12, aside: true, trayKind: "7d:gemini · 7 days" }, { name: "5 hours", pool: "Gemini", used: 3, aside: true, trayKind: "5h:gemini · 5 hours" }] },
  { provider: "opencode-go", name: "OpenCode Go", icon: "opencode", user: "k1",
    windows: [{ name: "5 hours", used: 8, trayKind: "5h" }, { name: "7 days", used: 21, trayKind: "7d" }, { name: "Month", used: 90, trayKind: "month" }] },
];

function server(lang, posts, over) {
  let cur = {
    theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd", dock: false, dockWindow: false, proxy: "",
    trayUsage: "claude|*", trayUsages: ["claude|*", "copilot", "usage:today"],
    version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425", proxyNow: "none", proxySource: "none",
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false }, ...over,
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") { posts.push(req.postDataJSON()); cur = { ...cur, ...req.postDataJSON() }; }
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

async function open(browser, lang, posts, { platform = "MacIntel", width = 900, over = {} } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 560 }, reducedMotion: "reduce" });
  await context.addInitScript((p) => Object.defineProperty(Navigator.prototype, "platform", { get: () => p }), platform);
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", server(lang, posts, over));
  await page.goto("http://magpie.test/?view=usage");
  await page.locator("#prefs").click();
  await openPart(page, "usage");
  await page.locator("#trayUsagePick button").waitFor();
  return { context, page, errors };
}

const LANGS = [
  ["en", "Display content", "All windows", "5 hours", "7 days"],
  ["zh", "显示内容", "全部窗口", "5 小时", "7 天"],
];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": menu bar content includes window choices", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const pick = async (page) => {
      await page.locator("#trayUsagePick button").click();
      await page.locator(".tray-content").waitFor();
      return page.locator(".tray-content .pm-child:visible");
    };
    const saved = async (page, posts, n) => {
      await page.waitForFunction(() => !prefsBusy);
      assert.equal(posts.length, n);
      return posts.at(-1);
    };
    for (const [lang, title, all, five, seven] of LANGS) {
      await t.test(lang, async () => {
        const posts = [];
        const { context, page, errors } = await open(browser, lang, posts);
        assert.equal(await page.locator("#trayUsageRow .name").innerText(), title);
        const items = await pick(page);
        assert.deepEqual(await items.locator(".pm-name").allTextContents(), [all, five, seven, "Opus"]);
        assert.equal(await items.first().getAttribute("aria-checked"), "true");
        await items.nth(1).click();
        const first = await saved(page, posts, 1);
        assert.deepEqual(first.trayWindows, { claude: ["5h"] });
        assert.deepEqual(first.trayUsages, ["claude|*", "copilot", "usage:today"]);
        await page.keyboard.press("Escape");
        await page.locator("#trayCostSegs button").first().click();
        assert.deepEqual((await saved(page, posts, 2)).trayWindows, first.trayWindows);
        assert.equal(posts[1].trayNoCost, true);
        await pick(page);
        assert.equal(await items.nth(1).getAttribute("aria-checked"), "true");
        await items.nth(2).click();
        assert.deepEqual((await saved(page, posts, 3)).trayWindows, {});
        await items.nth(3).click();
        assert.deepEqual((await saved(page, posts, 4)).trayWindows, { claude: ["7d:opus"] });
        await items.first().click();
        assert.deepEqual((await saved(page, posts, 5)).trayWindows, {});
        assert.equal(await page.locator("#trayNumberRow").isVisible(), false);
        assert.deepEqual(errors, []);
        await context.close();
      });
    }
    for (const [id, windows, labels, selected] of [
      ["cursor|c@d.e", {}, ["All windows", "Weekly", "Grok Bot", "Total"], 0],
      ["agy|g@h.i", {}, ["All windows", "Claude & GPT · 7 days", "Claude & GPT · 5 hours", "Gemini · 7 days", "Gemini · 5 hours"], 0],
      ["opencode-go|k1", { "opencode-go": ["name:month"] }, ["All windows", "5 hours", "7 days", "Month"], 3],
      ["copilot", {}, [], -1],
    ]) await t.test(id, async () => {
      const { context, page, errors } = await open(browser, "en", [], { over: { trayUsages: [id], trayWindows: windows } });
      const items = await pick(page);
      assert.deepEqual(await items.locator(".pm-name").allTextContents(), labels);
      if (selected >= 0) assert.equal(await items.nth(selected).getAttribute("aria-checked"), "true");
      assert.deepEqual(errors, []);
      await context.close();
    });
    for (const platform of ["Win32", "Linux x86_64", "MacIntel"]) await t.test(platform, async () => {
      const posts = [];
      const { context, page, errors } = await open(browser, "zh", posts, { platform, over: { trayUsage: "", trayUsages: [] } });
      const items = await pick(page);
      assert.equal(await items.count(), 0);
      const claude = page.locator(".tray-content .pm-item").filter({ hasText: "Claude Code" }).first();
      await claude.click();
      assert.deepEqual((await saved(page, posts, 1)).trayUsages, ["claude|a@b.c"]);
      assert.equal(await items.count(), 4);
      await items.nth(2).click();
      assert.deepEqual((await saved(page, posts, 2)).trayWindows, { claude: ["7d"] });
      await page.keyboard.press("Escape");
      assert.equal(await page.locator("#trayNumberRow").isVisible(), platform === "Win32");
      assert.equal(await page.locator("#trayBirdRow").isVisible(), platform === "MacIntel");
      assert.equal(await page.locator("#trayLogosRow").isVisible(), platform === "MacIntel");
      if (platform === "Win32") {
        await page.locator("#trayNumberSegs button").first().click();
        assert.equal((await saved(page, posts, 3)).trayNoNumber, true);
        assert.deepEqual(posts.at(-1).trayWindows, { claude: ["7d"] });
      }
      await pick(page);
      await claude.click();
      assert.equal(await items.count(), 0);
      assert.deepEqual(errors, []);
      await context.close();
    });
  });
}
