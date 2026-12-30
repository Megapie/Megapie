// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

function fixture(lang, direct = false) {
  const settings = { lang, theme: "light" };
  const iso = { on: false, claude: false, claudeDir: "/test/.claude-magpie-desktop" };
  let wired = direct;
  if (direct) iso.on = iso.claude = true;
  const posts = [];
  const state = () => ({
    agents: [{
      id: "claude-desktop", name: iso.on ? "Claude MegaPie" : "Claude Desktop", path: "/test/claude_desktop_config.json", icon: "claude-color", wired,
      fields: [{ key: "provider", label: "provider", value: wired ? "magpie" : "", options: [{ value: "magpie", label: "magpie", icon: "magpie" }] }],
      models: { shown: 2, listed: 2, by: [{ name: "OpenCode Go", icon: "opencode", n: 2 }], names: ["DeepSeek V4 Pro", "Exo Free"] },
      isolated: { ...iso },
      ...(direct ? { directCode: { id: "claude#magpie-desktop", name: "Claude Code · Claude MegaPie", icon: "claudecode-color" } } : {}),
    }, {
      id: "claude", name: "Claude Code", path: "/test/.claude/settings.json", icon: "claudecode-color", wired: false,
      fields: [{ key: "model", label: "model", value: "", options: [{ value: "relay/m1", label: "M1" }] }],
    }],
    profiles: [], settings,
  });
  async function serve(route) {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (req.method() === "POST") posts.push(decodeURIComponent(url.pathname));
    if (url.pathname === "/api/state") return json(state());
    if (decodeURIComponent(url.pathname) === "/api/agents/disconnect/claude#magpie-desktop") {
      direct = false;
      return json(state());
    }
    if (url.pathname === "/api/settings/desktop-isolated") {
      iso.on = req.postDataJSON().on;
      iso.claude = iso.on;
      iso.launcher = "/test/Applications/Claude MegaPie.app";
      return json(state());
    }
    if (url.pathname === "/api/agents/connect/claude-desktop") {
      wired = true;
      return json(state());
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/agents/cli") return json({ agents: {}, pending: false });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  }
  return { serve, posts };
}

const W = {
  en: "Claude MegaPie manages the Code tab. No separate setup is needed.",
  zh: "「Code」标签页由 Claude MegaPie 管理，无需单独接入。",
};
const cd = '.row.agent[data-id="claude-desktop"]';
const code = '.row.agent[data-id="claude#magpie-desktop"]';

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(W)) {
    for (const width of [1100, 640]) {
      test(`${engine} ${lang} ${width}px: Claude MegaPie explains the managed Code tab in Details`, async (t) => {
        const w = W[lang];
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await browser.newPage({ viewport: { width, height: 800 } });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(lang).serve);
        await page.goto("http://magpie.test/");
        await page.locator(cd).waitFor({ state: "attached" });
        if (await page.locator(`.agent-fold ${cd}`).count()) {
          await page.locator(".agent-more").click();
          await page.waitForFunction(() => !document.querySelector(".agent-fold-inner")?.inert);
        }
        assert.equal(await page.locator(`${cd} .name`).textContent(), "Claude Desktop");
        assert.equal(await page.locator(code).count(), 0);
        assert.equal(await page.locator('.row.agent[data-id="claude"] .ag-conn').count(), 1);
        const y = await page.evaluate(() => scrollY);
        await page.locator(`${cd} .ag-twin`).click();
        await page.locator(`${cd} .ag-conn.on`).waitFor();
        // the lit row is Claude MegaPie's; none named Claude Desktop is on
        assert.equal(await page.locator(`${cd} .name`).textContent(), "Claude MegaPie");
        assert.equal(await page.evaluate(() => scrollY), y, "a click scrolled the page");
        const lit = await page.locator(".row.agent").evaluateAll((rs) => rs.filter((r) => r.querySelector(".ag-conn.on")).map((r) => r.querySelector(".name").textContent));
        assert.ok(!lit.includes("Claude Desktop"), `on: ${lit}`);
        assert.equal(await page.locator(code).count(), 0);
        await page.locator(`${cd} .ag-link`).first().click();
        await page.locator(`${cd} .ag-exp .ag-isolated`).waitFor();
        const line = page.locator(`${cd} .ag-exp .ag-kv`, { hasText: w });
        assert.equal(await line.count(), 1, "missing Code tab status in Details");
        assert.equal(await line.locator(".ag-k").textContent(), "Claude Code");
        assert.equal(await line.locator("button, [role=switch], .field").count(), 0);
        const box = await line.locator(".ag-vl").boundingBox(), row = await page.locator(cd).boundingBox();
        assert.ok(box.x + box.width <= row.x + row.width + 1 && box.x + box.width <= width, `past the row: ${JSON.stringify([box, row])}`);
        assert.equal(await page.locator("select").count(), 0, "a native select");
        assert.deepEqual(errors, []);
      });
    }
  }

  test(`${engine}: remove an older direct connection without disconnecting Claude MegaPie`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    const fx = fixture("en", true);
    await page.route("**/*", fx.serve);
    await page.goto("http://magpie.test/");
    await page.locator(`${cd} .ag-link`).first().click();
    const remove = page.getByRole("button", { name: "Disconnect the separate Claude Code configuration" });
    await remove.click();
    await page.locator("#modal .disconnect-ask").getByRole("button", { name: "Disconnect and restore" }).click();
    await remove.waitFor({ state: "detached" });
    assert.ok(fx.posts.includes("/api/agents/disconnect/claude#magpie-desktop"));
    assert.equal(await page.locator(code).count(), 0);
    assert.equal(await page.locator(`${cd} .ag-conn.on`).count(), 1);
    assert.equal(await page.getByText(W.en).count(), 1);
  });
}
