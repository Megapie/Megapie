// Run with Node's test runner and Playwright on the module path; see README.md.
// The Claude MegaPie app's Code tab on a Claude Code folder of its own
// Under Advanced the option is always visible while the separate app is
// enabled. Check the folder, the restart message and both switch states.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const DIR = "/test/home/.claude-magpie-desktop";

function fixture(lang, iso) {
  const settings = { lang, theme: "light" };
  const posts = [];
  const state = () => ({
    agents: [{
      id: "claude-desktop", name: iso.on ? "Claude MegaPie" : "Claude Desktop", path: "/test/claude_desktop_config.json", icon: "claude-color", wired: true,
      fields: [{ key: "provider", label: "provider", value: "magpie", options: [{ value: "magpie", label: "magpie", icon: "magpie" }] }],
      models: { shown: 2, listed: 2, by: [{ name: "OpenCode Go", icon: "opencode", n: 2 }], names: ["DeepSeek V4 Pro", "Exo Free"] },
      isolated: { ...iso },
    }],
    profiles: [], settings,
  });
  async function serve(route) {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state());
    if (url.pathname === "/api/settings/desktop-isolated-claude") {
      const body = req.postDataJSON();
      posts.push(body);
      iso.claude = body.on;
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
  en: { adv: "Advanced", say: "Its own Claude Code folder", hint: `Its Code tab uses ${DIR}, without your CLAUDE.md, skills, plugins or history. Quit and reopen Claude MegaPie after a change.`, ok: "Saved — quit and reopen Claude MegaPie to use it", details: "Details" },
  zh: { adv: "高级", say: "这个分身自己的 Claude Code 文件夹", hint: `它的 Code 标签页使用 ${DIR}，不带你的 CLAUDE.md、技能、插件和历史记录。改动后退出并重新打开 Claude MegaPie。`, ok: "已保存——退出并重新打开 Claude MegaPie 后生效", details: "详情" },
};
const cd = '.row.agent[data-id="claude-desktop"]';
const more = `${cd} .ag-exp .ag-iso-more`;
const sw = `${more} .ag-iso-claude .lib-switch`;

async function open(engine, lang, width, iso, t) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  const page = await browser.newPage({ viewport: { width, height: 700 } });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const fx = fixture(lang, iso);
  await page.route("**/*", fx.serve);
  t.after(() => browser.close());
  await page.goto("http://magpie.test/");
  await page.locator(cd).waitFor();
  await page.locator(`${cd} .ag-link`, { hasText: W[lang].details }).click();
  await page.locator(`${cd} .ag-exp .ag-isolated`).waitFor();
  // the section comes from claudemagpie.js, imported when it first shows
  if (iso.on) await page.locator(more).waitFor({ state: "attached" });
  return { page, fx, errors };
}

const visible = (page) => page.locator(`${more} .ag-iso-claude`).isVisible();

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(W)) {
    for (const width of [1100, 640]) {
      test(`${engine} ${lang} ${width}px: Claude MegaPie's own Claude Code folder, under Advanced`, async (t) => {
        const w = W[lang];
        const { page, fx, errors } = await open(engine, lang, width, { on: true, launcher: "/test/Applications/Claude MegaPie.app", claude: false, claudeDir: DIR }, t);
        assert.equal(await page.locator(`${more} > summary`).count(), 0, "Advanced should not be collapsed");
        assert.equal(await page.locator(`${more} > .adv-title`).textContent(), w.adv);
        assert.equal(await visible(page), true, "hidden while off");

        const y = await page.evaluate(() => scrollY);
        const line = page.locator(`${more} .ag-iso-claude`);
        await line.waitFor();
        assert.equal(await line.locator(".ag-iso-claude-say").textContent(), w.say);
        assert.equal(await line.locator(".ag-hint").textContent(), w.hint);
        assert.equal(await page.locator(sw).getAttribute("aria-checked"), "false");
        const box = await line.boundingBox();
        assert.ok(box.x + box.width <= width && box.height > 0, JSON.stringify(box));

        await page.locator(sw).click();
        await page.waitForFunction((sel) => document.querySelector(sel)?.getAttribute("aria-checked") === "true", sw);
        assert.deepEqual(fx.posts, [{ on: true }]);
        assert.equal(await page.locator("#status").textContent(), w.ok);
        assert.equal(await visible(page), true, "shut by the redraw");
        // and off again, by its words: still open
        await line.locator(".ag-iso-claude-say").click();
        await page.waitForFunction((sel) => document.querySelector(sel)?.getAttribute("aria-checked") === "false", sw);
        assert.deepEqual(fx.posts, [{ on: true }, { on: false }]);
        assert.equal(await visible(page), true, "shut by the redraw");
        // the Claude MegaPie switch is still the first line
        assert.equal(await page.locator(`${cd} .ag-isolated .lib-switch`).getAttribute("aria-checked"), "true");

        assert.equal(await page.evaluate(() => scrollY), y, "a click scrolled the page");
        assert.equal(await page.locator("select").count(), 0, "a native select");
        assert.deepEqual(errors, []);
      });
    }
  }
  test(`${engine}: the enabled folder is immediately visible`, async (t) => {
    const { page, errors } = await open(engine, "en", 1100, { on: true, claude: true, claudeDir: DIR }, t);
    assert.equal(await visible(page), true);
    assert.equal(await page.locator(sw).getAttribute("aria-checked"), "true");
    assert.deepEqual(errors, []);
  });
  test(`${engine}: no Advanced section while Claude MegaPie is off`, async (t) => {
    const { page, errors } = await open(engine, "en", 1100, { on: false }, t);
    assert.equal(await page.locator(more).count(), 0);
    assert.equal(await page.locator(`${cd} .ag-iso-claude`).count(), 0);
    assert.deepEqual(errors, []);
  });
}
