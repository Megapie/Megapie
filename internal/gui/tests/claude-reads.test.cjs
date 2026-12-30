// Run with Node's test runner and Playwright on the module path; see README.md.
// Claude can be manual while other providers read automatically.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { provPrefsProviders, inEditor } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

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
    claudeUsers: ["a@example.com"],
    ...over,
  };
}

function server(lang, posts, over = {}) {
  let cur = settingsPayload({ lang, ...over });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings/quota-reads") {
      const body = req.postDataJSON();
      posts.push(body);
      if ("reads" in body) cur = { ...cur, quotaReads: body.reads || undefined };
      if ("claude" in body) cur = { ...cur, claudeReads: body.claude || undefined };
      return json(cur);
    }
    if (url.pathname === "/api/settings") {
      // the save of every other setting leaves this one as it is (api.go)
      if (req.method() === "POST") cur = { ...cur, ...req.postDataJSON(), quotaReads: cur.quotaReads, claudeReads: cur.claudeReads };
      return json(cur);
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/providers") return json(provPrefsProviders(["claude"], { claude: "Claude Code" }));
    if (url.pathname === "/api/claude/mode") return json({ tui: true });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}


async function opened(browser, t, width, serve, search = "") {
  const context = await browser.newContext({ viewport: { width, height: 560 }, reducedMotion: "reduce", colorScheme: "light" });
  t.after(() => context.close());
  const page = await context.newPage(), errors = [];
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", serve);
  if (search) {
    await page.goto("http://magpie.test/?view=settings");
    await page.locator("#setQ").fill(search);
    const link = page.locator("#provPrefLinks .agent-pref-link:visible", { hasText: search });
    await link.locator("button").click();
  } else {
    await page.goto("http://magpie.test/?view=providers&edit=claude");
  }
  await page.locator(".editor #claudeRunList #claudeExtraRow").waitFor();
  return { page, errors };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": Claude's allowance read only when asked", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());

    for (const [lang, name, auto, asked] of [
      ["en", "Claude allowance", "Automatic", "When I ask"],
      ["zh", "读取 Claude 额度", "自动", "仅手动"],
    ]) {
      for (const width of [980, 360]) {
        await t.test(lang + " " + width, async (t) => {
          const posts = [];
          const { page, errors } = await opened(browser, t, width, server(lang, posts));
          const row = page.locator(".editor #claudeReadsRow"), opts = row.locator(".opt");
          await opts.first().waitFor();
          assert.equal((await row.locator(".name").textContent()).trim(), name);
          assert.equal(await page.locator("#setPage-usage #claudeReadsRow").count(), 0);
          assert.equal(await page.locator(".editor #claudeRunList #claudeReadsRow").count(), 1);
          assert.deepEqual((await opts.allTextContents()).map((s) => s.trim()), [auto, asked]);
          assert.equal(await opts.nth(0).evaluate((b) => b.classList.contains("on")), true, "Automatic by default");
          await inEditor(page, row);
          await opts.nth(1).click();
          await page.waitForFunction(() => document.querySelectorAll("#claudeReadsRow .opt")[1]?.classList.contains("on"));
          assert.deepEqual(posts, [{ claude: "asked" }]);
          assert.equal(await page.locator("#quotaReadsSegs .opt").nth(0).getAttribute("aria-pressed"), "true");
          await opts.nth(0).click();
          await page.waitForFunction(() => document.querySelector("#claudeReadsRow .opt.on") === document.querySelector("#claudeReadsRow .opt"));
          assert.deepEqual(posts.at(-1), { claude: "" });
          assert.deepEqual(errors, []);
        });
      }
    }
    await t.test("Settings search opens Claude's allowance in its editor", async (t) => {
      const posts = [];
      const { page, errors } = await opened(browser, t, 980, server("zh", posts), "读取 Claude 额度");
      await page.locator(".editor #claudeReadsRow").waitFor();
      assert.deepEqual(posts, []);
      assert.deepEqual(errors, []);
    });
    await t.test("global manual mode takes priority", async (t) => {
      const { page, errors } = await opened(browser, t, 980, server("en", [], { quotaReads: "asked" }));
      assert.equal(await page.locator(".editor #claudeReadsRow").isVisible(), false);
      assert.deepEqual(errors, []);
    });
  });
}
